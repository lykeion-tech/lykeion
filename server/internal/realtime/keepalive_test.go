package realtime

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/jackc/pgx/v5/pgxpool"
	"lykeion/server/internal/store"
	"lykeion/server/internal/testutil"
)

// keepaliveLab serves one member's browser socket from its own pool, so a test
// can close the pool under the open socket.
func keepaliveLab(t *testing.T, ping time.Duration) (*websocket.Conn, *pgxpool.Pool) {
	t.Helper()
	env := testutil.Setup(t)
	ctx := t.Context()
	ws, user := uuid.New(), uuid.New()
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO "user"(id,email) VALUES($1,'keepalive@test')`, []any{user}},
		{`INSERT INTO workspace(id,slug,name) VALUES($1,'keepalive','keepalive')`, []any{ws}},
		{`INSERT INTO member(workspace_id,user_id,role) VALUES($1,$2,'member')`, []any{ws, user}},
	} {
		if _, err := env.Owner.Exec(ctx, q.sql, q.args...); err != nil {
			t.Fatal(err)
		}
	}
	pool, err := pgxpool.New(ctx, env.AppURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	h := &Hub{Store: &store.Store{Pool: pool}, Poll: 20 * time.Millisecond, Ping: ping}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.serveWS(w, r, user)
	}))
	t.Cleanup(srv.Close)
	c, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	if err := c.WriteJSON(map[string]any{"type": "subscribe", "workspace": ws, "cursor": 0}); err != nil {
		t.Fatal(err)
	}
	return c, pool
}

// read keeps reading so control frames are handled, and reports when the
// server closes the socket.
func read(c *websocket.Conn) <-chan error {
	closed := make(chan error, 1)
	go func() {
		for {
			if _, _, err := c.ReadMessage(); err != nil {
				closed <- err
				return
			}
		}
	}()
	return closed
}

func TestBrowserSocketPingsAQuietPeerAndStaysOpen(t *testing.T) {
	c, _ := keepaliveLab(t, 50*time.Millisecond)
	var pings atomic.Int32
	c.SetPingHandler(func(data string) error {
		pings.Add(1)
		return c.WriteControl(websocket.PongMessage, []byte(data), time.Now().Add(time.Second))
	})
	closed := read(c)
	select {
	case err := <-closed:
		t.Fatalf("socket closed: %v", err)
	case <-time.After(400 * time.Millisecond):
	}
	if n := pings.Load(); n < 3 {
		t.Fatalf("got %d pings in 400ms, want at least 3", n)
	}
}

func TestBrowserSocketDropsAPeerThatAnswersNoPings(t *testing.T) {
	c, _ := keepaliveLab(t, 50*time.Millisecond)
	c.SetPingHandler(func(string) error { return nil })
	closed := read(c)
	// Two missed pings plus the write allowance: 2*50ms + 2s.
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("a peer that never answered pings was kept open")
	}
}

func TestBrowserSocketSurvivesAFailedEventRead(t *testing.T) {
	c, pool := keepaliveLab(t, 50*time.Millisecond)
	var pings atomic.Int32
	c.SetPingHandler(func(data string) error {
		pings.Add(1)
		return c.WriteControl(websocket.PongMessage, []byte(data), time.Now().Add(time.Second))
	})
	closed := read(c)
	time.Sleep(60 * time.Millisecond)
	// Every later flush now fails to reach the database.
	pool.Close()
	select {
	case err := <-closed:
		t.Fatalf("a failed event read closed the socket: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	if pings.Load() == 0 {
		t.Fatal("the socket stopped serving after the failed read")
	}
}
