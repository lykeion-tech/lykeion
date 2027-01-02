package agent

import (
	"bytes"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
)

// KeyUpstream is a provider a colleague's run may call on the key the
// machine's owner saved.
type KeyUpstream struct {
	Name    string   // as people know it
	Base    string   // its address, without a trailing slash
	Strip   string   // a path prefix the CLI adds and the provider doesn't have
	XAPIKey bool     // it takes the key in X-Api-Key, not as a bearer token
	Routes  []string // what a run may call, such as "POST /v1/messages", after Strip
}

// Model calls only: files, batches, stored answers and the account stay out.
var (
	AnthropicKeys = KeyUpstream{Name: "Anthropic", Base: "https://api.anthropic.com", XAPIKey: true, Routes: []string{"POST /v1/messages", "POST /v1/messages/count_tokens"}}
	OpenAIKeys    = KeyUpstream{Name: "OpenAI", Base: "https://api.openai.com", Routes: []string{"POST /v1/responses", "POST /v1/responses/compact"}}
)

// KeyProxy passes one colleague's run's model calls on with the real key, so
// the run never holds it. The run knows the proxy by a key made for it alone;
// the address isn't secret, as Codex takes it on its command line.
type KeyProxy struct {
	*localProxy
	name, key string
	last      atomic.Pointer[keyAnswer] // to the latest model call
}

// StartKeyProxy serves until Close. key is asked at every request, so that
// removing the key cuts off open runs; "" means it was removed or replaced.
func StartKeyProxy(u KeyUpstream, key func() string) (*KeyProxy, error) {
	p := &KeyProxy{name: u.Name, key: "sk-lyk-" + rand.Text()}
	guard := func(pass http.Handler) http.Handler {
		routes := http.StripPrefix(u.Strip, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// The whole path must match, so ".." leads nowhere, encoded or not.
			if !slices.Contains(u.Routes, r.Method+" "+r.URL.Path) {
				http.NotFound(w, r)
				return
			}
			if r.Method == http.MethodPost {
				w = &keyAnswerWriter{ResponseWriter: w, last: &p.last}
			}
			saved := key()
			if saved == "" {
				refuseKey(w, "The machine's "+u.Name+" API key was removed or replaced during this run.")
				return
			}
			// Connection could name the key's header, which then isn't passed on.
			for _, h := range []string{"X-Api-Key", "Authorization", "Connection", "Upgrade"} {
				r.Header.Del(h)
			}
			if u.XAPIKey {
				r.Header.Set("X-Api-Key", saved)
			} else {
				r.Header.Set("Authorization", "Bearer "+saved)
			}
			pass.ServeHTTP(w, r)
		}))
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !p.knows(r.Header.Get("X-Api-Key")) && !p.knows(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")) {
				refuseKey(w, "This address serves only the run it was made for.")
				return
			}
			routes.ServeHTTP(w, r)
		})
	}
	// A provider quotes part of a key it refuses, and other errors could too.
	read := func(res *http.Response) error {
		if res.StatusCode < 400 {
			return nil
		}
		defer res.Body.Close()
		var body []byte
		if res.StatusCode == http.StatusUnauthorized {
			body = keyRefusal(u.Name + " refused the API key saved on this machine. Its owner must replace it.")
			res.Header = http.Header{"Content-Type": {"application/json"}, "X-Should-Retry": {"false"}}
		} else {
			said, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
			if err != nil {
				return err
			}
			body = diagnosticTokens.ReplaceAll(said, []byte("[REDACTED]"))
			res.Header.Del("Content-Length")
		}
		res.Body, res.ContentLength = io.NopCloser(bytes.NewReader(body)), int64(len(body))
		return nil
	}
	var err error
	p.localProxy, err = startLocalProxy(u.Name, u.Base, func(r *http.Request) { r.Header.Set("Accept-Encoding", "identity") }, read, guard)
	if err != nil {
		return nil, err
	}
	return p, nil
}

func (p *KeyProxy) knows(key string) bool {
	return subtle.ConstantTimeCompare([]byte(key), []byte(p.key)) == 1
}

func (p *KeyProxy) URL() string { return "http://" + p.ln.Addr().String() }

// Key is the run's own, good only at URL and only until Close.
func (p *KeyProxy) Key() string { return p.key }

func (p *KeyProxy) Close() { p.close() }

// keyAnswer is how a provider answered: the status and, of an error, the start.
type keyAnswer struct {
	status int
	body   []byte
}

// keyAnswerWriter notes an answer before it passes it on.
type keyAnswerWriter struct {
	http.ResponseWriter
	last *atomic.Pointer[keyAnswer]
	keyAnswer
}

func (w *keyAnswerWriter) WriteHeader(status int) {
	w.status = status
	w.last.Store(&keyAnswer{status: status})
	w.ResponseWriter.WriteHeader(status)
}

func (w *keyAnswerWriter) Write(b []byte) (int, error) {
	if w.status >= 400 {
		w.body = append(w.body, b[:min(len(b), 4096-len(w.body))]...)
		w.last.Store(&keyAnswer{w.status, slices.Clone(w.body)})
	}
	return w.ResponseWriter.Write(b)
}

// Unwrap lets the proxy flush a streamed answer.
func (w *keyAnswerWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// Explain gives a run that failed without a clear reason the one its last
// model call was refused for: Hermes says only "Internal error".
func (p *KeyProxy) Explain(res *Result) {
	a := p.last.Load()
	if res.Err == nil || res.Reason != "" && res.Reason != ReasonAgentError || a == nil || a.status < 400 {
		return
	}
	reason := classify(string(a.body))
	switch {
	case a.status == http.StatusUnauthorized:
		reason = ReasonSignIn
	case a.status == http.StatusPaymentRequired:
		reason = ReasonProviderQuota
	case reason == ReasonAgentError && (a.status == http.StatusTooManyRequests || a.status >= 500):
		reason = ReasonProviderNetwork
	case reason == ReasonAgentError:
		return
	}
	var said struct{ Error struct{ Message string } }
	if json.Unmarshal(a.body, &said); said.Error.Message == "" {
		said.Error.Message = fmt.Sprintf("%s answered HTTP %d", p.name, a.status)
	}
	res.Reason, res.Err = reason, errors.New(said.Error.Message)
}

// keyRefusal is an error as both Anthropic's and OpenAI's clients read it.
func keyRefusal(message string) []byte {
	return raw(map[string]any{"type": "error", "error": map[string]string{"type": "authentication_error", "code": "invalid_api_key", "message": message}})
}

func refuseKey(w http.ResponseWriter, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Should-Retry", "false")
	w.WriteHeader(http.StatusUnauthorized)
	w.Write(keyRefusal(message))
}
