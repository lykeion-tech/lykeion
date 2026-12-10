package slack

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	slackgo "github.com/slack-go/slack"

	"lykeion/server/internal/labmemory"
	"lykeion/server/internal/plan"
	"lykeion/server/internal/store"
	db "lykeion/server/pkg/db/generated"
)

// Message is an app_mention or message.im, transport-neutral.
type Message struct {
	EventID, AppID, User, Channel, ChannelType, TS, ThreadTS, Text string
	BotID, Subtype                                                 string
	HasFiles                                                       bool
}

const (
	helpText = "DM me, or @mention me in a channel, to ask about your workspace. Answers in a channel are visible to everyone in it, including people outside your Lykeion workspace. " +
		"/to-do <request> drafts a study in To-do. /new starts a new conversation. /clear deletes the current one."
	offlineText = "Your machine is offline. Connect it in Lykeion and ask again."
	filesText   = "Aristotle can't read Slack files yet; I answered from your text only."
	maxQuestion = 8000
)

// reply is a Slack call to make once the transaction has committed.
type reply struct {
	ephemeral bool
	text      string
}

func linkText(link string) string {
	return "Link your Slack account to Lykeion to ask Aristotle: " + link
}

// resolve finds the member behind a Slack user, re-checking membership on
// every event. An unbound user gets a fresh link token instead.
func (s *Service) resolve(ctx context.Context, inst db.SlackInstallation, slackUser string) (user uuid.UUID, bound bool, link string, err error) {
	err = s.Store.InWorkspace(ctx, inst.WorkspaceID, inst.InstalledBy, func(tx *store.Tx) error {
		b, err := tx.Q.GetSlackBinding(ctx, db.GetSlackBindingParams{InstallationID: inst.ID, SlackUserID: slackUser})
		if err == nil {
			if _, err = tx.Q.LockMember(ctx, db.LockMemberParams{WorkspaceID: inst.WorkspaceID, UserID: b.UserID}); err == nil {
				user, bound = b.UserID, true
				return nil
			}
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		link, err = s.MintLink(ctx, tx, inst, slackUser)
		return err
	})
	return
}

// HandleMessage turns a Slack message into an Ask Aristotle question as its
// linked sender, then reacts (or replies) in Slack after the commit.
func (s *Service) HandleMessage(ctx context.Context, inst db.SlackInstallation, m Message) (err error) {
	// file_share and thread_broadcast are new messages; other subtypes are
	// edits, joins and bot posts.
	newMessage := m.Subtype == "" || m.Subtype == "file_share" || m.Subtype == "thread_broadcast"
	if m.AppID != inst.AppID || m.BotID != "" || !newMessage || m.User == inst.BotUserID {
		return nil
	}
	key := "lyk:slack:event:" + inst.ID.String() + ":" + m.EventID
	if ok, err := s.Redis.SetNX(ctx, key, 1, time.Hour).Result(); err != nil || !ok {
		return err
	}
	// A failure before the question commits lets Slack's retry run again.
	committed := false
	defer func() {
		if err != nil && !committed {
			s.Redis.Del(context.WithoutCancel(ctx), key)
		}
	}()
	// A channel mention is answered in its thread; a top-level DM is answered
	// top-level.
	thread := m.ThreadTS
	if thread == "" && m.ChannelType != "im" {
		thread = m.TS
	}
	var (
		replies []reply
		react   bool
	)
	user, bound, link, err := s.resolve(ctx, inst, m.User)
	if err != nil {
		return err
	}
	c, err := s.session(inst)
	if err != nil {
		return err
	}
	opts := func(text string) []slackgo.MsgOption {
		o := []slackgo.MsgOption{slackgo.MsgOptionText(text, false)}
		if thread != "" {
			o = append(o, slackgo.MsgOptionTS(thread))
		}
		return o
	}
	say := func(r reply) error {
		if r.ephemeral {
			_, err := c.PostEphemeralContext(ctx, m.Channel, m.User, opts(r.text)...)
			return c.err(err)
		}
		_, _, err := c.PostMessageContext(ctx, m.Channel, opts(r.text)...)
		return c.err(err)
	}
	if !bound {
		committed = true
		return say(reply{true, linkText(link)})
	}
	if frozen, err := s.Plan.ReadOnly(ctx, inst.WorkspaceID); err != nil {
		return err
	} else if frozen {
		committed = true
		return say(reply{true, plan.ErrReadOnly.Error()})
	}
	text := strings.TrimSpace(strings.ReplaceAll(m.Text, "<@"+inst.BotUserID+">", ""))
	switch {
	case text == "":
		return say(reply{true, helpText})
	case utf8.RuneCountInString(text) > maxQuestion:
		return say(reply{true, "Questions can be up to 8000 characters."})
	}
	err = s.Store.InWorkspace(ctx, inst.WorkspaceID, user, func(tx *store.Tx) error {
		harness, err := tx.Q.SlackAristotleHarness(ctx, user)
		if err != nil {
			return err
		}
		if harness == "" {
			replies = append(replies, reply{false, offlineText})
			return nil
		}
		key := db.GetSlackChatParams{InstallationID: inst.ID, UserID: user, Channel: m.Channel, ThreadTs: thread}
		var chat db.LabChat
		sc, err := tx.Q.GetSlackChat(ctx, key)
		if errors.Is(err, pgx.ErrNoRows) {
			if chat, err = tx.Q.CreateLabChat(ctx); err == nil {
				_, err = tx.Q.UpsertSlackChat(ctx, db.UpsertSlackChatParams{InstallationID: inst.ID, UserID: user, Channel: key.Channel, ThreadTs: key.ThreadTs, LabChatID: chat.ID})
			}
		} else if err == nil {
			// A chat deleted in the dashboard is only soft-deleted: start a new one.
			if chat, err = tx.Q.GetPrivateLabChat(ctx, sc.LabChatID); errors.Is(err, pgx.ErrNoRows) {
				if chat, err = tx.Q.CreateLabChat(ctx); err == nil {
					_, err = tx.Q.UpsertSlackChat(ctx, db.UpsertSlackChatParams{InstallationID: inst.ID, UserID: user, Channel: key.Channel, ThreadTs: key.ThreadTs, LabChatID: chat.ID})
				}
			}
		}
		if err != nil {
			return err
		}
		run, err := labmemory.EnqueueWithContext(ctx, tx, s.AgentRuns, chat, user, text, nil, nil, harness, "")
		if err != nil {
			return err
		}
		title := []rune(text)
		if len(title) > 40 {
			title = append(title[:40], '…')
		}
		if err = tx.Q.TouchLabChat(ctx, db.TouchLabChatParams{ID: chat.ID, Title: string(title)}); err != nil {
			return err
		}
		_, err = tx.Q.CreateSlackPost(ctx, db.CreateSlackPostParams{InstallationID: inst.ID, UserID: user, Channel: m.Channel, ThreadTs: thread, MessageTs: m.TS, Kind: "answer", AgentRunID: &run.ID})
		react = true
		return err
	})
	if err != nil {
		return err
	}
	committed = true
	for _, r := range replies {
		if err := say(r); err != nil {
			return err
		}
	}
	if react {
		if err := c.AddReactionContext(ctx, "hourglass_flowing_sand", slackgo.NewRefToMessage(m.Channel, m.TS)); err != nil {
			return c.err(err)
		}
		if m.HasFiles {
			return say(reply{false, filesText})
		}
	}
	return nil
}
