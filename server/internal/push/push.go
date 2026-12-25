// Package push sends a workspace's phone notifications: decisions and gates
// that wait for a person, finished studies and autoresearch runs, and
// machines that stopped a study. Delivery goes through the Expo push service,
// which forwards to Apple Push Notification service and Firebase Cloud
// Messaging; the server sends nothing unless PUSH_PROVIDER=expo.
package push

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"lykeion/server/internal/plan"
	"lykeion/server/internal/records"
	"lykeion/server/internal/store"
	db "lykeion/server/pkg/db/generated"
)

// Message is one notification for one phone.
type Message struct {
	To        string         `json:"to"`
	Title     string         `json:"title,omitempty"`
	Body      string         `json:"body,omitempty"`
	Data      map[string]any `json:"data,omitempty"`
	Category  string         `json:"categoryId,omitempty"`
	Sound     string         `json:"sound,omitempty"`
	Priority  string         `json:"priority,omitempty"`
	ThreadID  string         `json:"threadId,omitempty"`
	ChannelID string         `json:"channelId,omitempty"`
}

// Sender delivers messages and answers the tokens the provider no longer knows.
type Sender func(ctx context.Context, msgs []Message) (dead []string, err error)

// Dispatcher turns committed workspace events into notifications on a worker
// of its own, so a slow provider never holds a request or a transaction.
type Dispatcher struct {
	Store  *store.Store
	Send   Sender
	Plan   *plan.Service // nil limits nothing
	events chan db.Event
}

func New(st *store.Store, send Sender) *Dispatcher {
	return &Dispatcher{Store: st, Send: send, events: make(chan db.Event, 1024)}
}

// relevant are the event types that can raise a push.
func relevant(typ string) bool {
	return typ == "inbox.created" || typ == "autoresearch_run.completed"
}

// Enqueue hands committed events to the worker without blocking; when the
// queue is full the event is dropped and logged, and the Inbox still has it.
func (d *Dispatcher) Enqueue(events []db.Event) {
	for _, e := range events {
		if !relevant(e.Type) {
			continue
		}
		select {
		case d.events <- e:
		default:
			slog.Warn("push queue full", "workspace", e.WorkspaceID, "type", e.Type)
		}
	}
}

// Run delivers queued events until ctx ends.
func (d *Dispatcher) Run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case e := <-d.events:
			if err := d.Deliver(ctx, e); err != nil {
				slog.Error("push", "workspace", e.WorkspaceID, "type", e.Type, "err", err)
			}
		}
	}
}

// Note is a notification before it is addressed to phones.
type Note struct {
	Users    []uuid.UUID
	Title    string
	Body     string
	Category string
	Data     map[string]any
}

// Deliver sends what one committed event means to the phones of its people.
func (d *Dispatcher) Deliver(ctx context.Context, e db.Event) error {
	var notes []Note
	var tokens []db.DeviceTokensForRow
	err := d.Store.InWorkspace(ctx, e.WorkspaceID, uuid.Nil, func(tx *store.Tx) error {
		var err error
		notes, err = Compose(ctx, tx, e)
		if err != nil || len(notes) == 0 {
			return err
		}
		var users []uuid.UUID
		for _, n := range notes {
			users = append(users, n.Users...)
		}
		// Composed first, so what is not sent now is not sent late either.
		st, err := d.Plan.State(ctx, tx)
		if err != nil || !st.Phone() {
			return err
		}
		tokens, err = tx.Q.DeviceTokensFor(ctx, db.DeviceTokensForParams{WorkspaceID: e.WorkspaceID, UserIds: users})
		return err
	})
	if err != nil || len(tokens) == 0 {
		return err
	}
	msgs := Address(notes, tokens)
	dead, err := d.Send(ctx, msgs)
	if len(dead) > 0 {
		derr := d.Store.InWorkspace(ctx, e.WorkspaceID, uuid.Nil, func(tx *store.Tx) error {
			for _, t := range dead {
				if err := tx.Q.DropDeviceToken(ctx, db.DropDeviceTokenParams{WorkspaceID: e.WorkspaceID, Token: t}); err != nil {
					return err
				}
			}
			return nil
		})
		if derr != nil {
			slog.Error("push drop tokens", "workspace", e.WorkspaceID, "err", derr)
		}
	}
	return err
}

// Address writes one message per note and phone of its people.
func Address(notes []Note, tokens []db.DeviceTokensForRow) []Message {
	var msgs []Message
	for _, n := range notes {
		for _, t := range tokens {
			for _, u := range n.Users {
				if u != t.UserID {
					continue
				}
				m := Message{To: t.Token, Title: n.Title, Body: n.Body, Data: n.Data, Category: n.Category,
					Sound: "default", Priority: "high"}
				if id, ok := n.Data["card_id"].(string); ok {
					m.ThreadID = id
				}
				if t.Platform == "android" {
					m.ChannelID = "lab"
				}
				msgs = append(msgs, m)
			}
		}
	}
	return msgs
}

// Compose reads what an event means for people, inside the workspace.
func Compose(ctx context.Context, tx *store.Tx, e db.Event) ([]Note, error) {
	var p struct {
		Item           *uuid.UUID `json:"inbox_item_id"`
		Card           *uuid.UUID `json:"card_id"`
		Run            *uuid.UUID `json:"run_id"`
		AutoresearchID *uuid.UUID `json:"autoresearch_id"`
	}
	if err := json.Unmarshal(e.Payload, &p); err != nil {
		return nil, err
	}
	switch e.Type {
	case "inbox.created":
		card := p.Card
		if card == nil {
			card = e.CardID
		}
		if p.Item == nil && card == nil {
			return nil, nil
		}
		items, err := tx.Q.ClaimInboxPushes(ctx, db.ClaimInboxPushesParams{WorkspaceID: e.WorkspaceID, ItemID: p.Item, CardID: card})
		if err != nil {
			return nil, err
		}
		var notes []Note
		for _, it := range items {
			var study *db.PushStudyRow
			if it.CardID != nil {
				s, err := tx.Q.PushStudy(ctx, db.PushStudyParams{WorkspaceID: e.WorkspaceID, ID: *it.CardID})
				if err != nil {
					return nil, err
				}
				study = &s
			}
			notes = append(notes, inboxNote(e.WorkspaceID, it, study))
		}
		return notes, nil
	case "autoresearch_run.completed":
		if p.AutoresearchID == nil || p.Run == nil {
			return nil, nil
		}
		ap, err := tx.Q.GetAutoresearch(ctx, db.GetAutoresearchParams{WorkspaceID: e.WorkspaceID, ID: *p.AutoresearchID})
		if err != nil {
			return nil, err
		}
		run, err := tx.Q.GetRun(ctx, db.GetRunParams{WorkspaceID: e.WorkspaceID, ID: *p.Run})
		if err != nil {
			return nil, err
		}
		users, err := tx.Q.AutoresearchRecipients(ctx, db.AutoresearchRecipientsParams{WorkspaceID: e.WorkspaceID, AutoresearchID: ap.ID})
		if err != nil || len(users) == 0 {
			return nil, err
		}
		body := firstLine(run.Report)
		if body == "" {
			body = "New results are ready to read."
		}
		return []Note{{Users: users, Title: ap.Title + " finished", Body: body, Category: "autoresearch",
			Data: map[string]any{"workspace_id": e.WorkspaceID.String(), "kind": "autoresearch", "path": "/w/" + e.WorkspaceID.String() + "/chat"}}}, nil
	}
	return nil, nil
}

var stageNames = map[string]string{"grounding": "Grounding", "hypotheses": "Hypotheses", "experimentation": "Experimentation", "validation": "Validation"}
var nextStage = map[string]string{"grounding": "Hypotheses", "hypotheses": "Experimentation", "experimentation": "Validation"}

func plural(n int32, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// inboxNote words an Inbox item for a lock screen. Gate sign-offs name the
// study's recorded sources, so the push says what the decision rests on.
func inboxNote(ws uuid.UUID, it db.InboxItem, study *db.PushStudyRow) Note {
	item := "/w/" + ws.String() + "?item=" + it.ID.String()
	n := Note{Users: []uuid.UUID{it.UserID}, Category: "inbox", Data: map[string]any{
		"workspace_id": ws.String(), "inbox_item_id": it.ID.String(), "kind": it.Kind, "path": item,
	}}
	title, column, stage, sources := "A study", "", "", ""
	if study != nil {
		column = study.BoardColumn
		title = fmt.Sprintf("'%s'", clip(strings.TrimSpace(study.Title), 60))
		stage = stageNames[study.BoardColumn]
		sources = plural(study.Sources, "recorded source", "recorded sources")
		n.Data["card_id"] = it.CardID.String()
		n.Data["path"] = "/studies/" + it.CardID.String() + "/decisions?ws=" + ws.String()
	}
	cause := ""
	if it.Cause != nil {
		cause = *it.Cause
	}
	switch {
	case it.Kind == "needs_decision" && cause == "no_jev":
		n.Title = "Ready for your sign-off"
		n.Body = fmt.Sprintf("%s finished %s (%s).", title, stage, sources)
		if next := nextStage[column]; next != "" {
			n.Body += " Ready for the " + next + " gate."
		}
		n.Category = "gate"
	case it.Kind == "needs_decision" && cause == "machine_failures", it.Kind == "machine_offline", it.Kind == "waiting_for_machine":
		n.Title = "Machine needs attention"
		n.Body = title + " is waiting: " + firstLine(it.Text)
		n.Category = "machine"
	case it.Kind == "needs_decision", it.Kind == "agent_decision":
		n.Title = "Decision needed"
		n.Body = title + ": " + firstLine(it.Text)
		n.Category = "decision"
	case it.Kind == "blocked":
		n.Title = "Study blocked"
		n.Body = fmt.Sprintf("%s stopped at %s and is waiting for your guidance.", title, stage)
		n.Category = "decision"
	case it.Kind == "done":
		n.Title = "Study finished"
		n.Body = fmt.Sprintf("%s is done (%s).", title, sources)
	case it.Kind == "study_report":
		n.Title = "Report ready"
		n.Body = title + "'s report is ready to read."
	case it.Kind == "autoresearch_failed":
		n.Title = "Autoresearch needs you"
		n.Body = firstLine(it.Text)
	default:
		n.Title = "Lykeion"
		n.Body = firstLine(it.Text)
	}
	if study != nil && study.Kind == "proof" {
		proofNote(&n, it, title, cause, study.Result)
		n.Data["path"] = item
	}
	n.Body = clip(n.Body, 220)
	return n
}

// proofNote words an item about a proof. It opens the item itself, since
// installed apps have no page for a proof, and is never a gate, which some
// phones can approve unread.
func proofNote(n *Note, it db.InboxItem, title, cause, result string) {
	switch {
	case it.Kind == "needs_decision" && cause == "statement_approval":
		n.Title, n.Body, n.Category = "Statement needs your approval", title+": read the statement before you approve it.", "decision"
	case n.Category == "gate":
		n.Title, n.Body, n.Category = "Decision needed", title+": "+firstLine(it.Text), "decision"
	case it.Kind == "blocked":
		n.Title, n.Body = "Proof blocked", title+" is waiting for your guidance."
	case it.Kind == "done" && result == records.Proved:
		n.Title, n.Body = "Proved", title+": Lean checked the proof."
	case it.Kind == "done" && result == records.Disproved:
		n.Title, n.Body = "Disproved", title+": Lean checked that the statement is false."
	case it.Kind == "done":
		n.Title, n.Body = "Proof ended", title+" ended without a result."
	}
}

// firstLine is the first non-empty line of text.
func firstLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		if line = strings.TrimSpace(strings.TrimLeft(line, "#*- ")); line != "" {
			return clip(line, 160)
		}
	}
	return ""
}

func clip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return strings.TrimSpace(string([]rune(s)[:n-1])) + "…"
}
