package releases

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Release is one release or tag of a project.
type Release struct {
	Version   string    `json:"version"`
	Title     string    `json:"title,omitempty"`
	Published time.Time `json:"published,omitzero"`
	Pre       bool      `json:"pre,omitempty"`
	URL       string    `json:"url,omitempty"`
	Notes     string    `json:"-"` // Markdown, shown through the Notes widget's escaping renderer
}

// Status is what a project shows: its latest release, or why there is none.
type Status struct {
	Latest  *Release
	Fetched time.Time
	Error   string
}

const (
	// Every: how long a fetched list is used before asking again.
	Every = 6 * time.Hour
	// MinForce: a refresh on demand asks again at most this often per repository.
	MinForce = time.Minute
	errRetry = 15 * time.Minute
	// rate limits: wait at least this long, and never longer than maxWait
	minWait  = time.Minute
	maxWait  = 24 * time.Hour
	maxNotes = 20000
	maxBody  = 2 << 20
	maxPages = 10 // GHCR lists tags in pages
)

// Fetcher holds the shared cache: one entry per repository for every
// widget and user.
type Fetcher struct {
	Now    func() time.Time
	client *http.Client
	ua     string
	// the services' addresses (tests point them at a fake)
	GitHubAPI, DockerAPI, GHCRAPI string

	mu       sync.Mutex
	src      map[string]*source
	hostWait map[string]time.Time // rate limited: no requests to this host before then
}

type source struct {
	list          []Release
	etag, lastMod string
	fetched       time.Time // last good answer (also "not modified")
	tried         time.Time
	retry         time.Time // after an error, not before
	err           string
	running       chan struct{}
}

// New makes a Fetcher. Requests follow redirects only on the same host.
func New(userAgent string) *Fetcher {
	c := &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 || !strings.EqualFold(req.URL.Host, via[0].URL.Host) {
			return errors.New("redirect to another host refused")
		}
		return nil
	}}
	return &Fetcher{Now: time.Now, client: c, ua: userAgent,
		GitHubAPI: "https://api.github.com", DockerAPI: "https://hub.docker.com", GHCRAPI: "https://ghcr.io",
		src: map[string]*source{}, hostWait: map[string]time.Time{}}
}

// Get returns the project's latest release. It asks the service when the
// cached list is older than Every (with force: older than MinForce), unless
// the service asked to wait. When nothing is cached yet it waits for the
// answer (or ctx); otherwise it answers from the cache while a fetch runs.
func (f *Fetcher) Get(ctx context.Context, p Project, token string, force bool) Status {
	key := p.Key()
	f.mu.Lock()
	s := f.src[key]
	if s == nil {
		s = &source{}
		f.src[key] = s
	}
	now := f.Now()
	need := s.tried.IsZero() || now.Sub(s.fetched) >= Every && !now.Before(s.retry) ||
		force && now.Sub(s.tried) >= MinForce
	if wait := f.hostWait[p.Host()]; now.Before(wait) && need {
		need = false
		if s.list == nil && s.err == "" {
			s.err = rateText(p, wait)
		}
	}
	if need && s.running == nil {
		s.running = make(chan struct{})
		s.tried = now
		go f.fetch(p, token, s)
	}
	ch := s.running
	empty := s.list == nil && s.err == ""
	f.mu.Unlock()
	if ch != nil && (empty || force) {
		select {
		case <-ch:
		case <-ctx.Done():
		}
	}
	return f.status(p)
}

// Peek returns what the cache holds for the project, without asking.
func (f *Fetcher) Peek(p Project) Status { return f.status(p) }

func (f *Fetcher) status(p Project) Status {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := f.src[p.Key()]
	if s == nil {
		return Status{}
	}
	st := Status{Fetched: s.fetched, Error: s.err}
	if s.list != nil {
		st.Latest = pick(s.list, p)
		if st.Latest == nil && st.Error == "" {
			st.Error = "no release matches"
			if len(s.list) == 0 {
				st.Error = "no releases yet"
			}
		}
	}
	return st
}

// Forget drops cached repositories that no project uses any more.
func (f *Fetcher) Forget(keep map[string]bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for k, s := range f.src {
		if !keep[k] && s.running == nil {
			delete(f.src, k)
		}
	}
}

func (f *Fetcher) fetch(p Project, token string, s *source) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	f.mu.Lock()
	etag, lastMod := s.etag, s.lastMod
	f.mu.Unlock()
	res, err := f.ask(ctx, p, token, etag, lastMod)
	f.mu.Lock()
	defer f.mu.Unlock()
	now := f.Now()
	var rl *rateLimited
	switch {
	case errors.As(err, &rl):
		f.hostWait[p.Host()] = rl.until
		s.retry = rl.until
		s.err = rateText(p, rl.until)
	case err != nil:
		s.retry = now.Add(errRetry)
		s.err = err.Error()
	default:
		if !res.notModified {
			s.list, s.etag, s.lastMod = res.list, res.etag, res.lastMod
			if s.list == nil {
				s.list = []Release{}
			}
		}
		s.fetched, s.err, s.retry = now, "", time.Time{}
	}
	close(s.running)
	s.running = nil
}

func rateText(p Project, until time.Time) string {
	t := "the service asks to wait until " + until.Local().Format("15:04")
	if p.Provider == GitHub {
		t += " (GitHub's rate limit: a GitHub token in the widget's settings raises it)"
	}
	return t
}

type rateLimited struct{ until time.Time }

func (e *rateLimited) Error() string { return "rate limited until " + e.until.Format(time.RFC3339) }

type answer struct {
	list          []Release
	etag, lastMod string
	notModified   bool
}

func (f *Fetcher) ask(ctx context.Context, p Project, token, etag, lastMod string) (answer, error) {
	switch p.Provider {
	case GitHub:
		hdr := map[string]string{"Accept": "application/vnd.github+json", "X-GitHub-Api-Version": "2022-11-28"}
		if token != "" {
			hdr["Authorization"] = "Bearer " + token
		}
		a, err := f.gitReleases(ctx, f.GitHubAPI+"/repos/"+p.Repo+"/releases?per_page=30", hdr, etag, lastMod)
		if err == nil && !a.notModified && len(a.list) == 0 {
			// projects that only tag
			var tags []struct{ Name string }
			if _, err := f.getJSON(ctx, f.GitHubAPI+"/repos/"+p.Repo+"/tags?per_page=100", hdr, "", "", &tags); err != nil {
				return a, err
			}
			for _, t := range tags {
				a.list = append(a.list, Release{Version: t.Name, URL: "https://github.com/" + p.Repo + "/releases/tag/" + url.PathEscape(t.Name), Pre: tagIsPre(t.Name)})
			}
			a.etag, a.lastMod = "", "" // the releases' tags don't say when tags change
		}
		return a, err
	case Forgejo:
		return f.gitReleases(ctx, strings.TrimRight(p.Base, "/")+"/api/v1/repos/"+p.Repo+"/releases?limit=30", map[string]string{"Accept": "application/json"}, etag, lastMod)
	case Docker:
		var doc struct {
			Results []struct {
				Name        string    `json:"name"`
				LastUpdated time.Time `json:"last_updated"`
			} `json:"results"`
		}
		m, err := f.getJSON(ctx, f.DockerAPI+"/v2/repositories/"+dockerPath(p.Repo)+"/tags?page_size=100&ordering=last_updated", nil, etag, lastMod, &doc)
		a := m.answer
		for _, t := range doc.Results {
			a.list = append(a.list, Release{Version: t.Name, Published: t.LastUpdated, Pre: tagIsPre(t.Name), URL: p.Page() + "/tags?name=" + url.QueryEscape(t.Name)})
		}
		return a, err
	case GHCR:
		var tok struct{ Token string }
		if _, err := f.getJSON(ctx, f.GHCRAPI+"/token?scope="+url.QueryEscape("repository:"+p.Repo+":pull"), nil, "", "", &tok); err != nil {
			return answer{}, fmt.Errorf("ghcr.io token: %w", err)
		}
		hdr := map[string]string{"Authorization": "Bearer " + tok.Token}
		var a answer
		next := f.GHCRAPI + "/v2/" + p.Repo + "/tags/list?n=1000"
		for i := 0; i < maxPages && next != ""; i++ {
			var doc struct{ Tags []string }
			b, err := f.getJSON(ctx, next, hdr, "", "", &doc)
			if err != nil {
				return a, err
			}
			for _, t := range doc.Tags {
				if _, ok := ParseVersion(t); ok {
					a.list = append(a.list, Release{Version: t, Pre: tagIsPre(t), URL: p.Page()})
				}
			}
			next = nextLink(f.GHCRAPI, b.link)
		}
		return a, nil
	}
	return answer{}, errors.New("unknown provider")
}

// gitReleases reads GitHub's or Forgejo's release list (the same fields).
func (f *Fetcher) gitReleases(ctx context.Context, u string, hdr map[string]string, etag, lastMod string) (answer, error) {
	var list []struct {
		TagName     string    `json:"tag_name"`
		Name        string    `json:"name"`
		Body        string    `json:"body"`
		HTMLURL     string    `json:"html_url"`
		PublishedAt time.Time `json:"published_at"`
		CreatedAt   time.Time `json:"created_at"`
		Prerelease  bool      `json:"prerelease"`
		Draft       bool      `json:"draft"`
	}
	m, err := f.getJSON(ctx, u, hdr, etag, lastMod, &list)
	a := m.answer
	if err != nil || a.notModified {
		return a, err
	}
	a.list = []Release{}
	for _, r := range list {
		if r.Draft || r.TagName == "" {
			continue
		}
		pub := r.PublishedAt
		if pub.IsZero() {
			pub = r.CreatedAt
		}
		link := r.HTMLURL
		if !webURL(link) {
			link = ""
		}
		a.list = append(a.list, Release{Version: clipText(r.TagName, 100), Title: clipText(r.Name, 200), Published: pub,
			Pre: r.Prerelease, URL: link, Notes: clipText(r.Body, maxNotes)})
	}
	return a, nil
}

type meta struct {
	answer
	link string
}

// getJSON fetches u and decodes it into v. A 304 answer leaves v alone.
func (f *Fetcher) getJSON(ctx context.Context, u string, hdr map[string]string, etag, lastMod string, v any) (meta, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return meta{}, err
	}
	req.Header.Set("User-Agent", f.ua)
	for k, val := range hdr {
		req.Header.Set(k, val)
	}
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	if lastMod != "" {
		req.Header.Set("If-Modified-Since", lastMod)
	}
	resp, err := f.client.Do(req)
	if err != nil {
		return meta{}, fmt.Errorf("%s: %w", req.URL.Host, unwrapURL(err))
	}
	defer resp.Body.Close()
	m := meta{answer: answer{etag: resp.Header.Get("ETag"), lastMod: resp.Header.Get("Last-Modified")}, link: resp.Header.Get("Link")}
	switch {
	case resp.StatusCode == http.StatusNotModified:
		m.notModified = true
		return m, nil
	case limited(resp):
		return m, &rateLimited{until: waitUntil(resp, f.Now())}
	case resp.StatusCode == http.StatusNotFound:
		return m, errors.New("not found: check the name (private repositories and images can't be read)")
	case resp.StatusCode != http.StatusOK:
		return m, fmt.Errorf("%s answered %s", req.URL.Host, resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return m, fmt.Errorf("%s: %w", req.URL.Host, err)
	}
	if len(b) > maxBody {
		return m, fmt.Errorf("%s: answer too large", req.URL.Host)
	}
	if err := json.Unmarshal(b, v); err != nil {
		return m, fmt.Errorf("%s: unexpected answer", req.URL.Host)
	}
	return m, nil
}

// limited: the service's rate limit (GitHub answers 403 with no requests left).
func limited(resp *http.Response) bool {
	if resp.StatusCode == http.StatusTooManyRequests {
		return true
	}
	return resp.StatusCode == http.StatusForbidden &&
		(resp.Header.Get("X-RateLimit-Remaining") == "0" || resp.Header.Get("Retry-After") != "")
}

// waitUntil reads Retry-After (seconds or a date) or X-RateLimit-Reset
// (Unix time); without either it waits an hour.
func waitUntil(resp *http.Response, now time.Time) time.Time {
	until := now.Add(time.Hour)
	if ra := resp.Header.Get("Retry-After"); ra != "" {
		if n, err := strconv.Atoi(ra); err == nil {
			until = now.Add(time.Duration(n) * time.Second)
		} else if t, err := http.ParseTime(ra); err == nil {
			until = t
		}
	} else if rs := resp.Header.Get("X-RateLimit-Reset"); rs != "" {
		if n, err := strconv.ParseInt(rs, 10, 64); err == nil {
			until = time.Unix(n, 0)
		}
	}
	if until.Before(now.Add(minWait)) {
		until = now.Add(minWait)
	}
	if until.After(now.Add(maxWait)) {
		until = now.Add(maxWait)
	}
	return until
}

// nextLink reads `Link: </v2/...?last=x&n=1000>; rel="next"`, only on the same server.
func nextLink(base, h string) string {
	for _, part := range strings.Split(h, ",") {
		if !strings.Contains(part, `rel="next"`) {
			continue
		}
		i, j := strings.IndexByte(part, '<'), strings.IndexByte(part, '>')
		if i < 0 || j < i {
			return ""
		}
		ref, err := url.Parse(part[i+1 : j])
		b, err2 := url.Parse(base)
		if err != nil || err2 != nil {
			return ""
		}
		u := b.ResolveReference(ref)
		if u.Host != b.Host {
			return ""
		}
		return u.String()
	}
	return ""
}

func unwrapURL(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

func webURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != ""
}

func clipText(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[:n]
	for !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}
