package slack

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"

	"lykeion/server/internal/store"
	db "lykeion/server/pkg/db/generated"
)

// slackEnd is Slack's end of a Socket Mode connection.
type slackEnd struct {
	*inFix
	conns   chan *websocket.Conn
	opens   atomic.Int32
	deleted atomic.Int32
	replies chan string // what the app posted to a response_url
	done    chan struct{}
}

// holdOpen opens the installation's connection against a fake Slack that refuses
// it with openErr when set.
func holdOpen(t *testing.T, openErr string) *slackEnd {
	t.Helper()
	e := &slackEnd{inFix: inSetup(t), conns: make(chan *websocket.Conn, 4), replies: make(chan string, 4), done: make(chan struct{})}
	web := e.S.APIURL
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/apps.connections.open":
			e.opens.Add(1)
			if r.Header.Get("Authorization") != "Bearer xapp-1-A1-2-app" {
				t.Errorf("connected with %q", r.Header.Get("Authorization"))
			}
			if openErr != "" {
				w.Write([]byte(`{"ok":false,"error":"` + openErr + `"}`))
				return
			}
			w.Write([]byte(`{"ok":true,"url":"` + strings.Replace(srv.URL, "http", "ws", 1) + `/link"}`))
		case "/link":
			c, err := (&websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}).Upgrade(w, r, nil)
			if err != nil {
				t.Error(err)
				return
			}
			if err := c.WriteMessage(websocket.TextMessage, []byte(`{"type":"hello","num_connections":1}`)); err != nil {
				t.Error(err)
			}
			e.conns <- c
		case "/reply":
			var in struct{ Text string }
			_ = json.NewDecoder(r.Body).Decode(&in)
			e.replies <- in.Text
			w.Write([]byte(`ok`))
		default:
			http.Redirect(w, r, web+r.URL.Path, http.StatusTemporaryRedirect)
		}
	}))
	t.Cleanup(srv.Close)
	e.S.APIURL = srv.URL
	e.S.DeleteChat = func(context.Context, *store.Tx, uuid.UUID, db.LabChat) error {
		e.deleted.Add(1)
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() { defer close(e.done); e.S.hold(ctx, e.WS, e.Inst.ID) }()
	t.Cleanup(func() { cancel(); e.ended(t) })
	return e
}

func (e *slackEnd) conn(t *testing.T) *websocket.Conn {
	t.Helper()
	select {
	case c := <-e.conns:
		t.Cleanup(func() { c.Close() })
		return c
	case <-time.After(10 * time.Second):
		t.Fatal("the app never connected")
		return nil
	}
}

func (e *slackEnd) ended(t *testing.T) {
	t.Helper()
	select {
	case <-e.done:
	case <-time.After(10 * time.Second):
		t.Fatal("the connection never ended")
	}
}

func (e *slackEnd) reply(t *testing.T) string {
	t.Helper()
	select {
	case s := <-e.replies:
		return s
	case <-time.After(10 * time.Second):
		t.Fatal("no reply")
		return ""
	}
}

// push delivers one envelope and waits for the app to acknowledge it.
func (e *slackEnd) push(t *testing.T, c *websocket.Conn, id, typ, payload string) {
	t.Helper()
	if err := c.WriteMessage(websocket.TextMessage, []byte(`{"envelope_id":"`+id+`","type":"`+typ+`","accepts_response_payload":false,"payload":`+payload+`}`)); err != nil {
		t.Fatal(err)
	}
	_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
	var ack struct {
		EnvelopeID string `json:"envelope_id"`
	}
	if err := c.ReadJSON(&ack); err != nil || ack.EnvelopeID != id {
		t.Fatalf("ack for %s: %+v, %v", id, ack, err)
	}
}

func TestSocketAnswersWhatPeopleSend(t *testing.T) {
	e := holdOpen(t, "")
	e.member(t, "a@lab.org", "UA", true)
	c := e.conn(t)
	e.push(t, c, "env-1", "events_api", `{"type":"event_callback","team_id":"T1","api_app_id":"A1","event_id":"Ev1","event":{"type":"message","user":"UA","text":"what is known?","ts":"2.1","channel":"D1","channel_type":"im"}}`)
	eventually(t, "the question was never queued", func() bool {
		return e.count(t, `SELECT count(*) FROM lab_message WHERE kind = 'question' AND body = 'what is known?'`) == 1
	})
	reply := e.S.APIURL + "/reply"
	e.push(t, c, "env-2", "slash_commands", `{"command":"/help","text":"","user_id":"UA","channel_id":"D1","response_url":"`+reply+`"}`)
	if got := e.reply(t); got != helpText {
		t.Fatalf("help: %q", got)
	}
	e.push(t, c, "env-3", "interactive", `{"type":"block_actions","user":{"id":"UA"},"channel":{"id":"D1"},"response_url":"`+reply+`","actions":[{"action_id":"`+ClearConfirmAction+`","block_id":"b","type":"button"}]}`)
	if got := e.reply(t); got != "Conversation deleted." {
		t.Fatalf("clear: %q", got)
	}
	if n := e.count(t, `SELECT count(*) FROM slack_chat`); n != 0 || e.deleted.Load() != 1 {
		t.Fatalf("%d conversations kept, %d deleted", n, e.deleted.Load())
	}
	if e.opens.Load() != 1 {
		t.Fatalf("connected %d times", e.opens.Load())
	}
}

func TestRemovingTheAppEndsItsConnection(t *testing.T) {
	e := holdOpen(t, "")
	e.push(t, e.conn(t), "env-1", "events_api", `{"type":"event_callback","team_id":"T1","api_app_id":"A1","event_id":"Ev1","event":{"type":"app_uninstalled"}}`)
	e.ended(t)
	if s, n := e.instStatus(t); s != "revoked" || n != 1 {
		t.Fatalf("status=%s events=%d", s, n)
	}
	// A revoked installation is not connected again.
	before := e.opens.Load()
	e.S.hold(context.Background(), e.WS, e.Inst.ID)
	if e.opens.Load() != before {
		t.Fatal("reconnected a revoked app")
	}
}

func TestATokenSlackRefusesRevokesTheApp(t *testing.T) {
	e := holdOpen(t, "invalid_auth")
	e.ended(t)
	if s, n := e.instStatus(t); s != "revoked" || n != 1 {
		t.Fatalf("status=%s events=%d", s, n)
	}
}
