// Package health pings tile URLs in the background and keeps the latest result per tile.
package health

import (
	"context"
	"crypto/tls"
	"net/http"
	"sync"
	"time"
)

type Result struct {
	Up        bool      `json:"up"`
	Code      int       `json:"code"`
	LatencyMs int64     `json:"latencyMs"`
	Error     string    `json:"error,omitempty"`
	Checked   time.Time `json:"checked"`
	// Fails counts failed checks in a row (0 when up).
	Fails int `json:"fails,omitempty"`
}

type Target struct {
	ID  int64
	URL string
}

// Source returns the current set of things to ping.
type Source func(ctx context.Context) ([]Target, error)

type Pinger struct {
	src      Source
	interval time.Duration
	client   *http.Client
	trigger  chan struct{}

	mu      sync.RWMutex
	results map[int64]Result
}

func New(src Source, interval time.Duration) *Pinger {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	// Homelab services often sit behind self-signed certs; a ping only reports reachability.
	tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} //nolint:gosec
	tr.MaxIdleConnsPerHost = 2
	return &Pinger{
		src:      src,
		interval: interval,
		client: &http.Client{
			Transport: tr,
			Timeout:   6 * time.Second,
			// Login redirects still mean "up"; don't follow them off-host.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		trigger: make(chan struct{}, 1),
		results: map[int64]Result{},
	}
}

func (p *Pinger) Results() map[int64]Result {
	p.mu.RLock()
	defer p.mu.RUnlock()
	out := make(map[int64]Result, len(p.results))
	for k, v := range p.results {
		out[k] = v
	}
	return out
}

// Interval is how often the checks run on their own.
func (p *Pinger) Interval() time.Duration { return p.interval }

// Kick schedules an immediate round (e.g. after a tile was added).
func (p *Pinger) Kick() {
	select {
	case p.trigger <- struct{}{}:
	default:
	}
}

func (p *Pinger) Run(ctx context.Context) {
	t := time.NewTicker(p.interval)
	defer t.Stop()
	p.round(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-p.trigger:
		}
		p.round(ctx)
	}
}

func (p *Pinger) round(ctx context.Context) {
	targets, err := p.src(ctx)
	if err != nil {
		return
	}
	sem := make(chan struct{}, 8)
	var wg sync.WaitGroup
	keep := map[int64]bool{}
	for _, tg := range targets {
		keep[tg.ID] = true
		wg.Add(1)
		sem <- struct{}{}
		go func(tg Target) {
			defer wg.Done()
			defer func() { <-sem }()
			r := p.check(ctx, tg.URL)
			p.mu.Lock()
			if !r.Up {
				r.Fails = p.results[tg.ID].Fails + 1
			}
			p.results[tg.ID] = r
			p.mu.Unlock()
		}(tg)
	}
	wg.Wait()
	p.mu.Lock()
	for id := range p.results {
		if !keep[id] {
			delete(p.results, id)
		}
	}
	p.mu.Unlock()
}

func (p *Pinger) check(ctx context.Context, url string) Result {
	start := time.Now()
	r := Result{Checked: start}
	code, err := p.do(ctx, http.MethodHead, url)
	// Some apps reject HEAD; retry with GET before calling it down.
	if err == nil && (code == http.StatusMethodNotAllowed || code == http.StatusNotImplemented || code == http.StatusNotFound) {
		code, err = p.do(ctx, http.MethodGet, url)
	}
	r.LatencyMs = time.Since(start).Milliseconds()
	if err != nil {
		r.Error = err.Error()
		return r
	}
	r.Code = code
	r.Up = code < 500
	return r
}

func (p *Pinger) do(ctx context.Context, method, url string) (int, error) {
	req, err := http.NewRequestWithContext(ctx, method, url, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("User-Agent", "CasaDash-healthcheck")
	resp, err := p.client.Do(req)
	if err != nil {
		return 0, err
	}
	resp.Body.Close()
	return resp.StatusCode, nil
}
