package agent

import (
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// fakeOpenRouter stands in for openrouter.ai until the test ends.
func fakeOpenRouter(t *testing.T, h http.HandlerFunc) {
	t.Helper()
	srv := httptest.NewServer(h)
	was := openRouterUpstream
	openRouterUpstream = srv.URL
	t.Cleanup(func() { openRouterUpstream = was; srv.Close() })
}

func testMeter(t *testing.T, h http.HandlerFunc) *openRouterMeter {
	t.Helper()
	fakeOpenRouter(t, h)
	m, err := startOpenRouterMeter()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.close)
	return m
}

func postMeter(t *testing.T, m *openRouterMeter) (int, string) {
	t.Helper()
	resp, err := http.Post(m.url()+"/chat/completions", "application/json", strings.NewReader(`{"stream":true}`))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(b)
}

// Each case is one call's response, in the pieces it is sent in, and what the
// meter then holds; the client always gets it whole.
func TestOpenRouterMeterCounts(t *testing.T) {
	const usage = `{"prompt_tokens":100,"completion_tokens":20,"total_tokens":120,"cost":0.001,"prompt_tokens_details":{"cached_tokens":40,"cache_write_tokens":10},"completion_tokens_details":{"reasoning_tokens":5}}`
	const sse, js = "text/event-stream", "application/json; charset=utf-8"
	event := func(usage string) string {
		return `data: {"id":"gen-1","choices":[],"usage":` + usage + "}\n\n"
	}
	full := Usage{InputTokens: 50, OutputTokens: 20, CacheReadTokens: 40, CacheWriteTokens: 10}
	for name, c := range map[string]struct {
		status int
		kind   string
		pieces []string
		ok     bool
		want   Usage
		cost   float64 // below zero for none
	}{
		"stream":            {200, sse, []string{": OPENROUTER PROCESSING\n\n", `data: {"choices":[{"delta":{"content":"hi"}}],"usage":null}` + "\n\n", event(usage), "data: [DONE]\n\n"}, true, full, 0.001},
		"split":             {200, sse, []string{"da", `ta: {"usage":{"prompt_tokens":100,"compl`, `etion_tokens":20,"cost":0.0`, `01,"prompt_tokens_details":{"cached_tokens":40,"cache_write_tokens":10}}}`, "\r", "\n\r\n"}, true, full, 0.001},
		"no last newline":   {200, sse, []string{strings.TrimSpace(event(usage))}, true, full, 0.001},
		"running totals":    {200, sse, []string{event(`{"prompt_tokens":100,"completion_tokens":1,"cost":0.0005}`), event(usage)}, true, full, 0.001},
		"JSON":              {200, js, []string{"{\n \"choices\": [],\n \"usage\": ", usage, "\n}"}, true, full, 0.001},
		"no cost":           {200, sse, []string{event(`{"prompt_tokens":100,"completion_tokens":20}`)}, true, Usage{InputTokens: 100, OutputTokens: 20}, -1},
		"out of credit":     {402, js, []string{`{"error":{"message":"Insufficient credits","code":402}}`}, false, Usage{}, -1},
		"cut off":           {200, sse, []string{`data: {"choices":[]}` + "\n\n"}, false, Usage{}, -1},
		"negative":          {200, sse, []string{event(`{"prompt_tokens":-100,"completion_tokens":-20,"cost":-1,"prompt_tokens_details":{"cached_tokens":-4}}`)}, true, Usage{}, -1},
		"infinite":          {200, sse, []string{event(`{"prompt_tokens":100,"completion_tokens":20,"cost":1e999}`)}, true, Usage{InputTokens: 100, OutputTokens: 20}, -1},
		"a line too long":   {200, sse, []string{"data: {\"x\":\"" + strings.Repeat("x", 1<<20), `","usage":` + usage + "}\n"}, false, Usage{}, -1},
		"after a long line": {200, sse, []string{"data: " + strings.Repeat("x", 3<<20) + "\n\n", event(usage)}, true, full, 0.001},
		"JSON too long":     {200, js, []string{`{"usage":` + usage + `,"x":"` + strings.Repeat("x", 1<<20) + `"}`}, false, Usage{}, -1},
	} {
		t.Run(name, func(t *testing.T) {
			m := testMeter(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", c.kind)
				w.WriteHeader(c.status)
				for _, p := range c.pieces {
					io.WriteString(w, p)
					w.(http.Flusher).Flush()
				}
			})
			if status, body := postMeter(t, m); status != c.status || body != strings.Join(c.pieces, "") {
				t.Errorf("the client got %d and %d bytes: %.200s", status, len(body), body)
			}
			got, ok := m.usage()
			cost := -1.0
			if got.CostUSD != nil {
				cost = *got.CostUSD
			}
			if got.CostUSD = nil; ok != c.ok || got != c.want || cost != c.cost {
				t.Errorf("counted %+v, cost %v, %v; want %+v, %v, %v", got, cost, ok, c.want, c.cost, c.ok)
			}
		})
	}
}

func TestOpenRouterMeterAddsUpCalls(t *testing.T) {
	calls := 0
	m := testMeter(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: {\"usage\":{\"prompt_tokens\":100,\"completion_tokens\":20,\"cost\":0.00%d,\"prompt_tokens_details\":{\"cached_tokens\":40,\"cache_write_tokens\":10}}}\n\n", calls)
	})
	if u, ok := m.usage(); ok || u != (Usage{}) {
		t.Errorf("before any call: %+v", u)
	}
	postMeter(t, m)
	postMeter(t, m)
	u, ok := m.usage()
	if !ok || u.CostUSD == nil || math.Abs(*u.CostUSD-0.003) > 1e-12 || u.InputTokens != 100 || u.OutputTokens != 40 || u.CacheReadTokens != 80 || u.CacheWriteTokens != 20 {
		t.Errorf("two calls: %+v", u)
	}
}

func TestOpenRouterMeterPassesOn(t *testing.T) {
	release := make(chan struct{})
	seen := make(chan *http.Request, 8)
	m := testMeter(t, func(w http.ResponseWriter, r *http.Request) {
		seen <- r
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: first\n\n")
		w.(http.Flusher).Flush()
		select {
		case <-release:
		case <-r.Context().Done():
		}
	})
	req, _ := http.NewRequest("POST", m.url()+"/chat/completions?a=b", strings.NewReader("{}"))
	req.Header.Set("Authorization", "Bearer sk-or-fake")
	req.Header.Set("Accept-Encoding", "gzip, br")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	// The upstream is still answering, so this waits for good if it is held.
	first := make([]byte, len("data: first\n\n"))
	if _, err := io.ReadFull(resp.Body, first); err != nil || string(first) != "data: first\n\n" {
		t.Fatalf("first chunk %q, %v", first, err)
	}
	close(release)
	r := <-seen
	if r.RequestURI != "/api/v1/chat/completions?a=b" || r.Host != strings.TrimPrefix(openRouterUpstream, "http://") {
		t.Errorf("sent to %s%s", r.Host, r.RequestURI)
	}
	if r.Header.Get("Authorization") != "Bearer sk-or-fake" || r.Header.Get("Accept-Encoding") != "identity" {
		t.Errorf("headers %v", r.Header)
	}
	for _, h := range []string{"X-Forwarded-For", "X-Forwarded-Host", "Forwarded", "Via"} {
		if r.Header.Get(h) != "" {
			t.Errorf("added %s: %s", h, r.Header.Get(h))
		}
	}

	// Only the run knows the address: any account on the machine can reach the port.
	bare, _ := http.NewRequest("POST", "http://"+m.ln.Addr().String()+"/api/v1/chat/completions", strings.NewReader("{}"))
	resp, err = http.DefaultClient.Do(bare)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("without the run's address it answered %d", resp.StatusCode)
	}

	root := strings.TrimSuffix(m.url(), "/api/v1")
	for _, path := range []string{"/other", "/", "/api/v1", "/api/v10/x", "/api/v1/../../other", "/api/v1/%2e%2e/%2e%2e/other"} {
		resp, err := http.Get(root + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("%s answered %d", path, resp.StatusCode)
		}
	}
	if len(seen) != 0 {
		t.Errorf("the upstream saw %s", (<-seen).RequestURI)
	}

	m.close()
	if resp, err := http.Get(m.url() + "/models"); err == nil {
		resp.Body.Close()
		t.Error("the port still answers after close")
	}
}

// An outage reaches OpenCode in words that park the run, not in a bare 502
// that would count against the agent.
func TestOpenRouterMeterSaysOpenRouterIsOut(t *testing.T) {
	m := testMeter(t, func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) })
	if code, body := postMeter(t, m); code != 502 || classify(body) != ReasonProviderNetwork {
		t.Fatalf("%d %q: %s", code, body, classify(body))
	}
	if _, ok := m.usage(); ok {
		t.Fatal("an outage was counted")
	}
}
