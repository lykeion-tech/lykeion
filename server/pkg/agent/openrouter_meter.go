package agent

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"path"
	"slices"
	"strings"
	"sync"
)

// openRouterUpstream is the one place a meter sends requests to. Only tests
// change it.
var openRouterUpstream = "https://openrouter.ai"

// openRouterMeterLine is the longest line of a stream, or JSON response, a
// meter holds to read; a longer one passes through uncounted.
const openRouterMeterLine = 1 << 20

// openRouterMeter passes one run's requests on to OpenRouter and adds up what
// each response says it cost: OpenCode ignores the charge and prices tokens
// from a list. The requests carry the person's key, so it keeps and logs
// nothing of them, and takes them only at an address the run alone knows: any
// account on the machine can reach the port.
//
// ponytail: a call cut off before its last chunk carries no usage and isn't
// counted; OpenRouter's /generation endpoint could fill it in.
type openRouterMeter struct {
	ln     net.Listener
	srv    *http.Server
	secret string // the first part of its path

	mu    sync.Mutex
	calls []Usage // one for each response that carried usage
}

func startOpenRouterMeter() (*openRouterMeter, error) {
	upstream, err := url.Parse(openRouterUpstream)
	if err != nil {
		return nil, err
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	m := &openRouterMeter{ln: ln, secret: "/" + rand.Text()}
	quiet := log.New(io.Discard, "", 0)
	proxy := &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(upstream)
			r.Out.Header.Set("Accept-Encoding", "identity") // or usage can't be read
		},
		ModifyResponse: m.read,
		FlushInterval:  -1,
		ErrorLog:       quiet,
		// In words classify knows, so an outage doesn't count against the agent.
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadGateway)
			io.WriteString(w, `{"error":{"code":502,"message":"connection error: could not reach OpenRouter"}}`)
		},
	}
	m.srv = &http.Server{ErrorLog: quiet, Handler: http.StripPrefix(m.secret, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Cleaned, so that ".." can't lead out, encoded or not.
		if !strings.HasPrefix(path.Clean(r.URL.Path), "/api/v1/") {
			http.NotFound(w, r)
			return
		}
		proxy.ServeHTTP(w, r)
	}))}
	go m.srv.Serve(ln)
	return m, nil
}

func (m *openRouterMeter) url() string {
	return "http://" + m.ln.Addr().String() + m.secret + "/api/v1"
}

func (m *openRouterMeter) close() {
	m.ln.Close() // Serve may not have taken it over yet
	m.srv.Close()
}

// meterNoProxy exempts the meter from the web proxy env names: a request to it
// holds the person's key and is plain http, which the proxy could read. Which
// variable a CLI goes by differs, so each gets what either exempted.
func meterNoProxy(env []string) []string {
	values := map[string]string{}
	for _, e := range env {
		k, v, _ := strings.Cut(e, "=")
		values[k] = v
	}
	var hosts []string
	for _, h := range strings.FieldsFunc(values["no_proxy"]+","+values["NO_PROXY"]+",127.0.0.1", func(r rune) bool { return r == ',' || r == ' ' }) {
		if !slices.Contains(hosts, h) {
			hosts = append(hosts, h)
		}
	}
	list := strings.Join(hosts, ",")
	if slices.Contains(hosts, "*") {
		list = "*" // some CLIs read it as every host only when it is alone
	}
	return []string{"no_proxy=" + list, "NO_PROXY=" + list}
}

// usage is what the run's calls came to, and whether any response said. The
// cost is nil when none carried one.
func (m *openRouterMeter) usage() (u Usage, ok bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, c := range m.calls {
		u.InputTokens += c.InputTokens
		u.OutputTokens += c.OutputTokens
		u.CacheReadTokens += c.CacheReadTokens
		u.CacheWriteTokens += c.CacheWriteTokens
		if c.CostUSD != nil {
			cost := *c.CostUSD
			if u.CostUSD != nil {
				cost += *u.CostUSD
			}
			u.CostUSD = &cost
		}
	}
	return u, len(m.calls) > 0
}

// read counts a response before OpenCode has all of it, so a run that ends on
// it is charged for it.
func (m *openRouterMeter) read(res *http.Response) error {
	switch kind, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type")); kind {
	case "text/event-stream":
		res.Body = &meteredStream{ReadCloser: res.Body, m: m, call: -1}
	case "application/json":
		// An error here comes again when the rest is read.
		b, _ := io.ReadAll(io.LimitReader(res.Body, openRouterMeterLine+1))
		if len(b) <= openRouterMeterLine {
			m.count(b, -1)
		}
		res.Body = struct {
			io.Reader
			io.Closer
		}{io.MultiReader(bytes.NewReader(b), res.Body), res.Body}
	}
	return nil
}

// count takes in the usage body carries, if any, and returns its place in
// calls. A response's later usage replaces its earlier one, at call.
func (m *openRouterMeter) count(body []byte, call int) int {
	var r struct {
		Usage *struct {
			Prompt     int64       `json:"prompt_tokens"`
			Completion int64       `json:"completion_tokens"` // reasoning included
			Cost       json.Number `json:"cost"`
			Details    struct {
				Cached  int64 `json:"cached_tokens"`
				Written int64 `json:"cache_write_tokens"`
			} `json:"prompt_tokens_details"`
		} `json:"usage"`
	}
	if json.Unmarshal(body, &r) != nil || r.Usage == nil {
		return call
	}
	u := Usage{OutputTokens: max(0, r.Usage.Completion), CacheReadTokens: max(0, r.Usage.Details.Cached), CacheWriteTokens: max(0, r.Usage.Details.Written)}
	u.InputTokens = max(0, r.Usage.Prompt-u.CacheReadTokens-u.CacheWriteTokens)
	// Float64 refuses a missing number and one too large to be finite.
	if cost, err := r.Usage.Cost.Float64(); err == nil && cost >= 0 {
		u.CostUSD = &cost
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if call < 0 {
		m.calls = append(m.calls, u)
		return len(m.calls) - 1
	}
	m.calls[call] = u
	return call
}

// meteredStream reads the data lines of an event stream as it passes.
type meteredStream struct {
	io.ReadCloser
	m    *openRouterMeter
	line []byte // the line so far
	long bool   // it is too long to hold
	call int    // where this response is counted, -1 until it is
}

func (s *meteredStream) Read(p []byte) (int, error) {
	n, err := s.ReadCloser.Read(p)
	for rest := p[:n]; len(rest) > 0; {
		part, after, ended := bytes.Cut(rest, []byte("\n"))
		rest = after
		if s.long = s.long || len(s.line)+len(part) > openRouterMeterLine; !s.long {
			s.line = append(s.line, part...)
		}
		if ended {
			s.endLine()
		}
	}
	if err == io.EOF {
		s.endLine()
	}
	return n, err
}

func (s *meteredStream) endLine() {
	if data, ok := bytes.CutPrefix(s.line, []byte("data:")); ok && !s.long {
		s.call = s.m.count(data, s.call)
	}
	s.line, s.long = s.line[:0], false
}
