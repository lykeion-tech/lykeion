//go:build unix

package e2e

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"lykeion/server/internal/auth"
	"lykeion/server/internal/flow"
	"lykeion/server/internal/handler"
	"lykeion/server/internal/realtime"
	"lykeion/server/internal/service"
	"lykeion/server/internal/storage"
	"lykeion/server/internal/store"
	"lykeion/server/internal/testutil"
)

// demoLab is the hero video's lab: the real router and realtime hub over a
// seeded workspace, with no daemon and no engine, so only the director's
// beats change anything.
type demoLab struct {
	mux     *http.ServeMux
	iss     auth.Issuer
	fixture demoFixture
	hub     *realtime.Hub
}

func newDemoLab(t *testing.T, env *testutil.Env, base string) demoLab {
	t.Helper()
	st := &store.Store{Pool: env.App}
	hub := &realtime.Hub{Store: st, Redis: env.Redis}
	st.Publish = hub.Publish
	t.Cleanup(func() { hub.Close() })
	blobs := storage.Local{Dir: t.TempDir()}
	runs := &service.AgentRuns{Store: st, Blobs: blobs, MCPURL: base + "/mcp/sources"}
	engine := &flow.Engine{Store: st, AgentRuns: runs, Blobs: blobs}
	mail := &codeMail{codes: map[string]string{}}
	iss := auth.Issuer{Secret: []byte("demo-lab-signing-secret-01234567"), TTL: 24 * time.Hour}
	h := &handler.H{Store: st, JWT: iss, Mail: mail, Limit: auth.Limiter{R: env.Redis}, Hub: hub, AgentRuns: runs, Blobs: blobs, Engine: engine}
	f, err := seedDemoLab(context.Background(), st)
	must(t, err)
	owner := func(w http.ResponseWriter, r *http.Request) bool {
		cookie, err := r.Cookie("lyk_session")
		if err != nil {
			http.Error(w, "sign in required", 401)
			return false
		}
		if _, email, err := iss.Parse(cookie.Value); err != nil || email != labEmail {
			http.Error(w, "lab owner required", 403)
			return false
		}
		return true
	}
	mux := http.NewServeMux()
	mux.Handle("/", handler.NewRouter(h))
	// Returns any email's login code without auth: safe only because this lab is _test.go-only on loopback. Never copy into a real handler.
	mux.HandleFunc("GET /lab/code", func(w http.ResponseWriter, r *http.Request) {
		mail.mu.Lock()
		code := mail.codes[strings.ToLower(r.URL.Query().Get("email"))]
		mail.mu.Unlock()
		if code == "" {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(code))
	})
	mux.HandleFunc("GET /lab/demo-fixture", func(w http.ResponseWriter, r *http.Request) {
		if !owner(w, r) {
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(f)
	})
	mux.HandleFunc("POST /lab/demo/step", func(w http.ResponseWriter, r *http.Request) {
		if !owner(w, r) {
			return
		}
		beat, err := strconv.Atoi(r.URL.Query().Get("beat"))
		if err != nil || beat < 0 || beat >= len(demoBeats()) {
			http.Error(w, "no such beat", 400)
			return
		}
		if err := demoStep(r.Context(), st, blobs, f, beat); err != nil {
			http.Error(w, err.Error(), 409)
			return
		}
		w.WriteHeader(204)
	})
	return demoLab{mux: mux, iss: iss, fixture: f, hub: hub}
}

// TestDemoLab serves the hero video's lab until interrupted. It runs only when
// LYK_DEMO_LAB names a loopback address.
func TestDemoLab(t *testing.T) {
	addr := os.Getenv("LYK_DEMO_LAB")
	if addr == "" {
		t.Skip("set LYK_DEMO_LAB=host:port to serve the hero video's demo lab")
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil || net.ParseIP(host) == nil || !net.ParseIP(host).IsLoopback() {
		t.Fatal("LYK_DEMO_LAB must name a loopback IP and port")
	}
	env := testutil.Setup(t)
	lab := newDemoLab(t, env, "http://"+addr)
	srv := &http.Server{Addr: addr, Handler: lab.mux}
	done := make(chan error, 1)
	go func() { done <- srv.ListenAndServe() }()
	t.Logf("demo lab serving on http://%s", addr)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	select {
	case <-ctx.Done():
	case err := <-done:
		t.Fatalf("demo lab stopped: %v", err)
	}
	shut, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	srv.Shutdown(shut)
}
