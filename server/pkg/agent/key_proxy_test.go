package agent

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const testRealKey = "sk-ant-api03-the-real-key-wxyz"

// testKeyProxy is u's proxy with upstream played by h, which gets what the
// provider would.
func testKeyProxy(t *testing.T, u KeyUpstream, key func() string, h http.HandlerFunc) *KeyProxy {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	u.Base = srv.URL
	p, err := StartKeyProxy(u, key)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	return p
}

func realKey() string { return testRealKey }

// askKeyProxy sends one request as a CLI does and returns the answer.
func askKeyProxy(t *testing.T, p *KeyProxy, method, path, header, value string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(method, p.URL()+path, strings.NewReader(`{"stream":true}`))
	if err != nil {
		t.Fatal(err)
	}
	if header != "" {
		req.Header.Set(header, value)
	}
	resp, err := http.DefaultClient.Do(req)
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

func TestKeyProxySwapsTheKey(t *testing.T) {
	for _, tc := range []struct {
		name     string
		upstream KeyUpstream
		path     string
		own      string // the provider's header for the key
		want     string
		other    string
	}{
		{"anthropic", AnthropicKeys, "/v1/messages?beta=true", "X-Api-Key", testRealKey, "Authorization"},
		{"openai", OpenAIKeys, "/v1/responses", "Authorization", "Bearer " + testRealKey, "X-Api-Key"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			seen := make(chan *http.Request, 2)
			p := testKeyProxy(t, tc.upstream, realKey, func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				if string(body) != `{"stream":true}` {
					t.Errorf("body %q", body)
				}
				seen <- r
				w.Header().Set("Content-Type", "text/event-stream")
				io.WriteString(w, "data: first\n\n")
				w.(http.Flusher).Flush()
				io.WriteString(w, "data: last\n\n")
			})
			for header, value := range map[string]string{"x-api-key": p.Key(), "Authorization": "Bearer " + p.Key()} {
				code, body := askKeyProxy(t, p, "POST", tc.path, header, value)
				if code != 200 || body != "data: first\n\ndata: last\n\n" {
					t.Fatalf("%s: %d %q", header, code, body)
				}
				r := <-seen
				if r.RequestURI != tc.path || r.Header.Get(tc.own) != tc.want || r.Header.Get(tc.other) != "" {
					t.Errorf("%s: upstream got %s %v", header, r.RequestURI, r.Header)
				}
				for h, values := range r.Header {
					if strings.Contains(strings.Join(values, ""), p.Key()) {
						t.Errorf("the run's key reached the provider in %s", h)
					}
				}
			}
		})
	}
}

// The provider doesn't have the part of the path a CLI needs to see.
func TestKeyProxyStripsThePrefix(t *testing.T) {
	u := KeyUpstream{Name: "X", Strip: "/anthropic", Routes: []string{"POST /v1/messages"}}
	seen := make(chan string, 1)
	p := testKeyProxy(t, u, realKey, func(_ http.ResponseWriter, r *http.Request) { seen <- r.RequestURI })
	if code, _ := askKeyProxy(t, p, "POST", "/anthropic/v1/messages", "x-api-key", p.Key()); code != 200 || <-seen != "/v1/messages" {
		t.Fatalf("answered %d", code)
	}
	if code, _ := askKeyProxy(t, p, "POST", "/v1/messages", "x-api-key", p.Key()); code != 404 {
		t.Fatalf("without the prefix it answered %d", code)
	}
}

func TestKeyProxyRefusesStrangers(t *testing.T) {
	p := testKeyProxy(t, AnthropicKeys, realKey, func(_ http.ResponseWriter, r *http.Request) { t.Errorf("upstream got %s", r.URL) })
	other, err := StartKeyProxy(AnthropicKeys, realKey)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if other.Key() == p.Key() {
		t.Fatal("two runs share a key")
	}
	for _, value := range []string{"", "sk-lyk-wrong", other.Key(), testRealKey} {
		for _, header := range []string{"x-api-key", "Authorization"} {
			v := value
			if header == "Authorization" {
				v = "Bearer " + v
			}
			if code, body := askKeyProxy(t, p, "POST", "/v1/messages", header, v); code != 401 || strings.Contains(body, testRealKey) {
				t.Errorf("%s %q: %d %s", header, v, code, body)
			}
		}
	}
}

func TestKeyProxyAllowsOnlyModelCalls(t *testing.T) {
	for _, tc := range []struct {
		u                 KeyUpstream
		method, path, why string
	}{
		{AnthropicKeys, "GET", "/v1/messages", "another method"},
		{AnthropicKeys, "POST", "/v1/files", "files"},
		{AnthropicKeys, "POST", "/v1/messages/batches", "batches"},
		{AnthropicKeys, "POST", "/v1/messages/../files", "a way out"},
		{AnthropicKeys, "POST", "/v1/messages/%2e%2e/files", "an encoded way out"},
		{AnthropicKeys, "POST", "//v1/messages", "a doubled slash"},
		{OpenAIKeys, "GET", "/v1/responses/resp_1", "stored answers"},
		{OpenAIKeys, "GET", "/v1/models", "the account's models"},
	} {
		p := testKeyProxy(t, tc.u, realKey, func(_ http.ResponseWriter, r *http.Request) { t.Errorf("%s: upstream got %s", tc.why, r.RequestURI) })
		if code, _ := askKeyProxy(t, p, tc.method, tc.path, "x-api-key", p.Key()); code != 404 {
			t.Errorf("%s: %s %s answered %d", tc.why, tc.method, tc.path, code)
		}
	}
}

// Codex shortens a long conversation with a call of its own.
func TestKeyProxyLetsCodexCompact(t *testing.T) {
	seen := make(chan string, 1)
	p := testKeyProxy(t, OpenAIKeys, realKey, func(_ http.ResponseWriter, r *http.Request) { seen <- r.RequestURI })
	if code, _ := askKeyProxy(t, p, "POST", "/v1/responses/compact", "x-api-key", p.Key()); code != 200 || <-seen != "/v1/responses/compact" {
		t.Fatalf("answered %d", code)
	}
}

// A run can't turn its call into another protocol, or drop the machine's key.
func TestKeyProxyDropsConnectionHeaders(t *testing.T) {
	seen := make(chan http.Header, 1)
	p := testKeyProxy(t, AnthropicKeys, realKey, func(_ http.ResponseWriter, r *http.Request) { seen <- r.Header })
	for _, connection := range []string{"Upgrade", "X-Api-Key"} {
		req, _ := http.NewRequest("POST", p.URL()+"/v1/messages", strings.NewReader("{}"))
		req.Header.Set("x-api-key", p.Key())
		req.Header.Set("Connection", connection)
		req.Header.Set("Upgrade", "websocket")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if h := <-seen; h.Get("Upgrade") != "" || h.Get("X-Api-Key") != testRealKey {
			t.Errorf("Connection: %s: upstream got %v", connection, h)
		}
	}
}

func TestKeyProxyKeyRemovedMidRun(t *testing.T) {
	now := testRealKey
	calls := 0
	p := testKeyProxy(t, AnthropicKeys, func() string { return now }, func(http.ResponseWriter, *http.Request) { calls++ })
	if code, _ := askKeyProxy(t, p, "POST", "/v1/messages", "x-api-key", p.Key()); code != 200 {
		t.Fatal(code)
	}
	now = ""
	code, body := askKeyProxy(t, p, "POST", "/v1/messages", "x-api-key", p.Key())
	if code != 401 || calls != 1 || !strings.Contains(body, "The machine's Anthropic API key was removed or replaced during this run.") {
		t.Fatalf("%d, %d calls: %s", code, calls, body)
	}
}

// A provider quotes the end of the key it refuses.
func TestKeyProxyHidesARefusedKey(t *testing.T) {
	p := testKeyProxy(t, AnthropicKeys, realKey, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Key", "wxyz")
		w.WriteHeader(401)
		io.WriteString(w, `{"error":"bad key sk-...wxyz"}`)
	})
	req, _ := http.NewRequest("POST", p.URL()+"/v1/messages", strings.NewReader("{}"))
	req.Header.Set("x-api-key", p.Key())
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	// Claude Code asks again for minutes unless it is told not to.
	if resp.StatusCode != 401 || resp.Header.Get("X-Key") != "" || resp.Header.Get("X-Should-Retry") != "false" || strings.Contains(string(b), "wxyz") ||
		!strings.Contains(string(b), "Anthropic refused the API key saved on this machine. Its owner must replace it.") {
		t.Fatalf("%d %v %s", resp.StatusCode, resp.Header, b)
	}
}

// Any refusal could quote the key, whole or in part, and a run's transcript
// keeps what it reads.
func TestKeyProxyHidesAKeyInAnyError(t *testing.T) {
	for _, status := range []int{400, 403, 429, 500} {
		said := `{"error":{"message":"insufficient_quota for ` + testRealKey + `, sk-proj-****wxyz and sk-pr...wxyz. Retry task-12."}}`
		p := testKeyProxy(t, OpenAIKeys, realKey, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Retry-After", "7")
			w.WriteHeader(status)
			io.WriteString(w, said)
		})
		code, body := askKeyProxy(t, p, "POST", "/v1/responses", "Authorization", "Bearer "+p.Key())
		const want = "insufficient_quota for [REDACTED], [REDACTED] and [REDACTED]. Retry task-12."
		if code != status || body != `{"error":{"message":"`+want+`"}}` {
			t.Errorf("%d: %d %s", status, code, body)
		}
		res := Result{Err: errors.New("Internal error"), Reason: ReasonAgentError}
		if p.Explain(&res); res.Err.Error() != want {
			t.Errorf("%d: the run failed with %v", status, res.Err)
		}
	}
}

// A colour code before a key leaves a letter there.
func TestDiagnosticHidesAKeyAfterALetter(t *testing.T) {
	var tail diagnosticTail
	tail.Write([]byte("\x1b[0m" + testRealKey + " in task-12"))
	if got := tail.String(); got != "[0m[REDACTED] in task-12" {
		t.Fatal(got)
	}
}

func TestKeyProxyOutage(t *testing.T) {
	p := testKeyProxy(t, AnthropicKeys, realKey, func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) })
	code, body := askKeyProxy(t, p, "POST", "/v1/messages", "x-api-key", p.Key())
	if code != 502 || !strings.Contains(body, "connection error: could not reach Anthropic") || classify(body) != ReasonProviderNetwork {
		t.Fatalf("%d %s", code, body)
	}
}

// Hermes fails with "Internal error" whatever its provider said, so the
// pass-through says it. What a CLI explains itself stays.
func TestKeyProxyExplainsAFailedRun(t *testing.T) {
	quota := `{"error":{"message":"You exceeded your current quota.","code":"insufficient_quota"}}`
	for _, tc := range []struct {
		name        string
		status      int
		body        string
		was         string
		want, words string
	}{
		{"refused key", 401, `{}`, ReasonAgentError, ReasonSignIn, "OpenAI refused the API key saved on this machine. Its owner must replace it."},
		{"no credit", 429, quota, ReasonAgentError, ReasonProviderQuota, "You exceeded your current quota."},
		{"payment required", 402, `{"error":{"message":"Insufficient Balance"}}`, "", ReasonProviderQuota, "Insufficient Balance"},
		{"busy", 429, `slow down`, ReasonAgentError, ReasonProviderNetwork, "OpenAI answered HTTP 429"},
		{"down", 503, `{}`, ReasonAgentError, ReasonProviderNetwork, "OpenAI answered HTTP 503"},
		{"bad request", 400, `{"error":{"message":"no such model"}}`, ReasonAgentError, ReasonAgentError, "Internal error"},
		{"answered", 200, `ok`, ReasonAgentError, ReasonAgentError, "Internal error"},
		{"explained by the CLI", 401, `{}`, ReasonContextExhausted, ReasonContextExhausted, "Internal error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := testKeyProxy(t, OpenAIKeys, realKey, func(w http.ResponseWriter, r *http.Request) {
				if got := r.Header.Get("Accept-Encoding"); got != "identity" {
					t.Errorf("asked for %q, which can't be read here", got)
				}
				w.WriteHeader(tc.status)
				io.WriteString(w, tc.body)
			})
			req, _ := http.NewRequest("POST", p.URL()+"/v1/responses", strings.NewReader("{}"))
			req.Header.Set("Authorization", "Bearer "+p.Key())
			req.Header.Set("Accept-Encoding", "gzip, br")
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			res := Result{Err: errors.New("Internal error"), Reason: tc.was}
			p.Explain(&res)
			if res.Reason != tc.want || res.Err.Error() != tc.words {
				t.Errorf("%q, %v", res.Reason, res.Err)
			}
		})
	}
	p := testKeyProxy(t, OpenAIKeys, func() string { return "" }, nil)
	askKeyProxy(t, p, "POST", "/v1/responses", "Authorization", "Bearer "+p.Key())
	res := Result{Err: errors.New("Internal error"), Reason: ReasonAgentError}
	if p.Explain(&res); res.Reason != ReasonSignIn || !strings.Contains(res.Err.Error(), "removed or replaced during this run") {
		t.Errorf("a removed key: %q, %v", res.Reason, res.Err)
	}
	p = testKeyProxy(t, OpenAIKeys, realKey, func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) })
	askKeyProxy(t, p, "POST", "/v1/responses", "Authorization", "Bearer "+p.Key())
	res = Result{Err: errors.New("Internal error"), Reason: ReasonAgentError}
	if p.Explain(&res); res.Reason != ReasonProviderNetwork {
		t.Errorf("an outage: %q, %v", res.Reason, res.Err)
	}
	res = Result{}
	if p.Explain(&res); res.Err != nil || res.Reason != "" {
		t.Errorf("a clean run: %+v", res)
	}
}

func TestKeyProxyEndsWithTheRun(t *testing.T) {
	p := testKeyProxy(t, AnthropicKeys, realKey, func(http.ResponseWriter, *http.Request) {})
	p.Close()
	if resp, err := http.Post(p.URL()+"/v1/messages", "application/json", nil); err == nil {
		resp.Body.Close()
		t.Fatal("the port still answers after close")
	}
}
