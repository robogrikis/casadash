// Package agent is the CasaDash Docker agent: a tiny HTTP gateway that runs next to a Docker
// daemon (e.g. on an LXC that runs Docker) and lets a CasaDash server list containers and
// start/stop/restart them, and nothing else.
//
// Unlike a generic socket proxy, it allow-lists exact operations (no create, exec, kill,
// delete, images, volumes...) and requires a bearer token.
package agent

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const MinTokenLen = 16

var actionPath = regexp.MustCompile(`^(?:/v[0-9.]+)?/containers/([a-zA-Z0-9][a-zA-Z0-9_.-]*)/(start|stop|restart)$`)
var listPath = regexp.MustCompile(`^(?:/v[0-9.]+)?/containers/json$`)
var pingPath = regexp.MustCompile(`^(?:/v[0-9.]+)?/_ping$`)

type Agent struct {
	token []byte
	proxy *httputil.ReverseProxy
}

// New returns an agent forwarding allowed calls to dockerEndpoint
// (unix:///var/run/docker.sock or tcp://host:port).
func New(dockerEndpoint, token string) (*Agent, error) {
	if len(token) < MinTokenLen {
		return nil, fmt.Errorf("agent token must be at least %d characters", MinTokenLen)
	}
	u, err := url.Parse(dockerEndpoint)
	if err != nil {
		return nil, err
	}
	tr := &http.Transport{MaxIdleConns: 4, IdleConnTimeout: 60 * time.Second, ResponseHeaderTimeout: 60 * time.Second}
	target := &url.URL{Scheme: "http", Host: "docker"}
	switch u.Scheme {
	case "unix":
		path := u.Path
		tr.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", path)
		}
	case "tcp", "http":
		target.Host = u.Host
	default:
		return nil, fmt.Errorf("unsupported docker endpoint %q (use unix:// or tcp://)", dockerEndpoint)
	}
	p := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.Out.Host = target.Host
			pr.Out.Header.Del("Authorization") // never forward our token
		},
		Transport: tr,
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			slog.Warn("docker unreachable", "err", err)
			http.Error(w, `{"message":"agent cannot reach docker: `+jsonSafe(err.Error())+`"}`, http.StatusBadGateway)
		},
	}
	return &Agent{token: []byte(token), proxy: p}, nil
}

func (a *Agent) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !a.authorized(r) {
		time.Sleep(500 * time.Millisecond) // slow down guessing
		deny(w, http.StatusUnauthorized, "missing or wrong agent token")
		return
	}
	// No allowed operation needs a request body; never forward one.
	r.Body = http.NoBody
	r.ContentLength = 0
	r.Header.Del("Content-Type")
	path := r.URL.Path
	switch {
	case r.Method == http.MethodGet && pingPath.MatchString(path):
		r.URL.RawQuery = ""
	case r.Method == http.MethodGet && listPath.MatchString(path):
		q := url.Values{}
		if r.URL.Query().Get("all") != "" {
			q.Set("all", "1")
		}
		r.URL.RawQuery = q.Encode()
	case r.Method == http.MethodPost && actionPath.MatchString(path):
		q := url.Values{}
		if t := r.URL.Query().Get("t"); t != "" && isDigits(t) { // stop/restart timeout
			q.Set("t", t)
		}
		r.URL.RawQuery = q.Encode()
		slog.Info("container action", "path", path, "from", r.RemoteAddr)
	default:
		deny(w, http.StatusForbidden, "operation not allowed by casadash agent")
		return
	}
	a.proxy.ServeHTTP(w, r)
}

func (a *Agent) authorized(r *http.Request) bool {
	h := r.Header.Get("Authorization")
	tok, ok := strings.CutPrefix(h, "Bearer ")
	return ok && subtle.ConstantTimeCompare([]byte(tok), a.token) == 1
}

// Run serves the agent until ctx is done.
func Run(ctx context.Context, addr, dockerEndpoint, token string) error {
	a, err := New(dockerEndpoint, token)
	if err != nil {
		return err
	}
	srv := &http.Server{Addr: addr, Handler: a, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 120 * time.Second}
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(sctx)
	}()
	slog.Info("CasaDash agent listening", "addr", addr, "docker", dockerEndpoint)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func deny(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_, _ = fmt.Fprintf(w, `{"message":%q}`, msg)
}

func isDigits(s string) bool {
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return len(s) > 0 && len(s) < 5
}

func jsonSafe(s string) string {
	return strings.NewReplacer(`"`, `'`, `\`, `/`, "\n", " ").Replace(s)
}
