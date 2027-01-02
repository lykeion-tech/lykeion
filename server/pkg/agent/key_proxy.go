package agent

import (
	"bytes"
	"crypto/rand"
	"crypto/subtle"
	"io"
	"net/http"
	"slices"
	"strings"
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
	OpenAIKeys    = KeyUpstream{Name: "OpenAI", Base: "https://api.openai.com", Routes: []string{"POST /v1/responses"}}
)

// KeyProxy passes one colleague's run's model calls on with the real key, so
// the run never holds it. The run knows the proxy by a key made for it alone;
// the address isn't secret, as Codex takes it on its command line.
type KeyProxy struct {
	*localProxy
	key string
}

// StartKeyProxy serves until Close. key is asked at every request, so that
// removing the key cuts off open runs; "" means it was removed or replaced.
func StartKeyProxy(u KeyUpstream, key func() string) (*KeyProxy, error) {
	p := &KeyProxy{key: "sk-lyk-" + rand.Text()}
	guard := func(pass http.Handler) http.Handler {
		routes := http.StripPrefix(u.Strip, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// The whole path must match, so ".." leads nowhere, encoded or not.
			if !slices.Contains(u.Routes, r.Method+" "+r.URL.Path) {
				http.NotFound(w, r)
				return
			}
			saved := key()
			if saved == "" {
				refuseKey(w, "The machine's "+u.Name+" API key was removed or replaced during this run.")
				return
			}
			r.Header.Del("X-Api-Key")
			r.Header.Del("Authorization")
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
	// A provider quotes part of a key it refuses.
	read := func(res *http.Response) error {
		if res.StatusCode != http.StatusUnauthorized {
			return nil
		}
		res.Body.Close()
		body := keyRefusal(u.Name + " refused the API key saved on this machine. Its owner must replace it.")
		res.Header = http.Header{"Content-Type": {"application/json"}, "X-Should-Retry": {"false"}}
		res.Body, res.ContentLength = io.NopCloser(bytes.NewReader(body)), int64(len(body))
		return nil
	}
	var err error
	p.localProxy, err = startLocalProxy(u.Name, u.Base, func(*http.Request) {}, read, guard)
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
