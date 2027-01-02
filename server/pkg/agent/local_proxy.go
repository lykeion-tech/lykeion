package agent

import (
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
)

// localProxy passes one run's requests on to one provider from a port of this
// machine, which any account on it can reach: guard decides whose requests
// pass. The requests carry a key, so it keeps and logs nothing of them.
type localProxy struct {
	ln  net.Listener
	srv *http.Server
}

func startLocalProxy(name, base string, edit func(*http.Request), read func(*http.Response) error, guard func(http.Handler) http.Handler) (*localProxy, error) {
	upstream, err := url.Parse(base)
	if err != nil {
		return nil, err
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	quiet := log.New(io.Discard, "", 0)
	p := &localProxy{ln: ln, srv: &http.Server{ErrorLog: quiet, Handler: guard(&httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(upstream)
			edit(r.Out)
		},
		ModifyResponse: read,
		FlushInterval:  -1,
		ErrorLog:       quiet,
		// In words classify knows, so an outage doesn't count against the agent.
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadGateway)
			fmt.Fprintf(w, `{"error":{"code":502,"message":"connection error: could not reach %s"}}`, name)
		},
	})}}
	go p.srv.Serve(ln)
	return p, nil
}

func (p *localProxy) close() {
	p.ln.Close() // Serve may not have taken it over yet
	p.srv.Close()
}
