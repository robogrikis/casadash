// Package diag helps build the diagnostics report: it keeps the most recent
// log lines in memory and replaces addresses, secrets and emails in text with
// placeholders, so the report can be shared in a bug report.
package diag

import (
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
)

// Ring keeps the last lines written to it. Use it as (part of) the log output.
type Ring struct {
	mu    sync.Mutex
	lines []string
	next  int
	full  bool
	part  string
}

func NewRing(n int) *Ring { return &Ring{lines: make([]string, max(1, n))} }

func (r *Ring) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.part + string(p)
	parts := strings.Split(s, "\n")
	r.part = parts[len(parts)-1]
	if len(r.part) > 4096 {
		r.part = r.part[:4096]
	}
	for _, l := range parts[:len(parts)-1] {
		if len(l) > 2000 {
			l = l[:2000] + "…"
		}
		r.lines[r.next] = l
		r.next = (r.next + 1) % len(r.lines)
		if r.next == 0 {
			r.full = true
		}
	}
	return len(p), nil
}

// Lines returns the kept lines, oldest first.
func (r *Ring) Lines() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.full {
		return append([]string(nil), r.lines[:r.next]...)
	}
	return append(append([]string(nil), r.lines[r.next:]...), r.lines[:r.next]...)
}

// Redactor replaces secrets, host names, IP addresses and emails with
// placeholders. The same address always gets the same placeholder, so a
// report still shows which errors belong together.
type Redactor struct {
	secrets []string
	hosts   map[string]string // lower-case host -> placeholder
	keep    map[string]bool
	n       map[string]int // per placeholder kind
}

func NewRedactor() *Redactor {
	r := &Redactor{hosts: map[string]string{}, keep: map[string]bool{}, n: map[string]int{}}
	for _, h := range []string{"localhost", "127.0.0.1", "::1", "0.0.0.0", "github.com", "api.github.com", "raw.githubusercontent.com"} {
		r.keep[h] = true
	}
	return r
}

// Secret registers a value that must never appear in the report.
func (r *Redactor) Secret(v string) {
	v = strings.TrimSpace(v)
	if len(v) >= 4 && !strings.Contains(v, "••••") {
		r.secrets = append(r.secrets, v)
	}
}

// Keep marks a public host (e.g. one a plugin's manifest names) as safe to show.
func (r *Redactor) Keep(host string) {
	if h := hostOf(host); h != "" {
		r.keep[h] = true
	}
}

// Address registers an address the user configured: a URL, host or host:port.
func (r *Redactor) Address(v string) {
	if h := hostOf(v); h != "" {
		r.label(h)
	}
}

// label returns the placeholder for a host (registering it), or the host
// itself if it is safe to show.
func (r *Redactor) label(h string) string {
	h = strings.ToLower(strings.Trim(h, "[]"))
	if h == "" || r.keep[h] {
		return h
	}
	if p, ok := r.hosts[h]; ok {
		return p
	}
	kind := "host"
	if ip, err := netip.ParseAddr(h); err == nil {
		switch {
		case ip.IsLoopback() || ip.IsUnspecified():
			return h
		case ip.IsPrivate() || ip.IsLinkLocalUnicast():
			kind = "lan-ip"
		default:
			kind = "ip"
		}
	}
	r.n[kind]++
	p := fmt.Sprintf("<%s-%d>", kind, r.n[kind])
	r.hosts[h] = p
	return p
}

func hostOf(v string) string {
	v = strings.TrimSpace(v)
	if v == "" || strings.HasPrefix(v, "unix:") || strings.HasPrefix(v, "/") {
		return ""
	}
	if strings.Contains(v, "://") {
		u, err := url.Parse(v)
		if err != nil {
			return ""
		}
		return strings.ToLower(u.Hostname())
	}
	if h, _, err := net.SplitHostPort(v); err == nil {
		return strings.ToLower(h)
	}
	if strings.ContainsAny(v, " /?#@") {
		return ""
	}
	return strings.ToLower(strings.Trim(v, "[]"))
}

var (
	reURL   = regexp.MustCompile(`(?i)\b([a-z][a-z0-9+.-]*://)([^/\s@"'<>]+@)?(\[[0-9a-f:.]+\]|[^/\s:"'<>?#\[\]]+)`)
	reEmail = regexp.MustCompile(`(?i)\b[a-z0-9._%+-]+@[a-z0-9.-]+\.[a-z]{2,}\b`)
	reV4    = regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}\b`)
	reV6    = regexp.MustCompile(`(?i)(?:\b[0-9a-f]{1,4})?(?::[0-9a-f]{0,4}){2,7}`)
	reLook  = regexp.MustCompile(`(?i)\blookup ([a-z0-9_.-]+)`)
	reToken = regexp.MustCompile(`\bcdt_[a-z2-7]{6,}`) // CasaDash API tokens
	reHome  = regexp.MustCompile(`(/home/|/Users/|\\Users\\)[^/\\\s"']+`)
)

// Hide returns s with only the secrets (and API tokens) replaced: for the
// admin's own log view, where addresses are useful and theirs to see.
func (r *Redactor) Hide(s string) string {
	secrets := append([]string(nil), r.secrets...)
	sort.Slice(secrets, func(i, j int) bool { return len(secrets[i]) > len(secrets[j]) })
	for _, v := range secrets {
		s = strings.ReplaceAll(s, v, "••••")
	}
	return reToken.ReplaceAllString(s, "cdt_••••")
}

// Clean returns s with secrets, configured hosts, URLs, IPs and emails replaced.
func (r *Redactor) Clean(s string) string {
	if s == "" {
		return s
	}
	secrets := append([]string(nil), r.secrets...)
	sort.Slice(secrets, func(i, j int) bool { return len(secrets[i]) > len(secrets[j]) })
	for _, v := range secrets {
		s = strings.ReplaceAll(s, v, "••••")
	}
	s = reToken.ReplaceAllString(s, "cdt_••••")
	s = reEmail.ReplaceAllString(s, "<email>")
	s = reHome.ReplaceAllString(s, "${1}<user>")
	s = reURL.ReplaceAllStringFunc(s, func(m string) string {
		sub := reURL.FindStringSubmatch(m)
		user := ""
		if sub[2] != "" {
			user = "<user>@"
		}
		return sub[1] + user + r.label(sub[3])
	})
	s = reLook.ReplaceAllStringFunc(s, func(m string) string {
		return "lookup " + r.label(reLook.FindStringSubmatch(m)[1])
	})
	// configured names, longest first, as whole words
	names := make([]string, 0, len(r.hosts))
	for h := range r.hosts {
		names = append(names, h)
	}
	sort.Slice(names, func(i, j int) bool { return len(names[i]) > len(names[j]) })
	for _, h := range names {
		s = replaceWord(s, h, r.hosts[h])
	}
	s = reV4.ReplaceAllStringFunc(s, func(m string) string {
		if _, err := netip.ParseAddr(m); err != nil {
			return m
		}
		return r.label(m)
	})
	s = reV6.ReplaceAllStringFunc(s, func(m string) string {
		if _, err := netip.ParseAddr(m); err != nil || strings.Count(m, ":") < 2 {
			return m
		}
		return r.label(m)
	})
	return s
}

// replaceWord replaces name (case-insensitively) where it is not part of a
// longer word or host name.
func replaceWord(s, name, with string) string {
	ls := strings.ToLower(s)
	var b strings.Builder
	i := 0
	for {
		j := strings.Index(ls[i:], name)
		if j < 0 {
			break
		}
		j += i
		end := j + len(name)
		if wordEdge(ls, j-1, true) && wordEdge(ls, end, false) {
			b.WriteString(s[i:j])
			b.WriteString(with)
		} else {
			b.WriteString(s[i:end])
		}
		i = end
	}
	b.WriteString(s[i:])
	return b.String()
}

func wordEdge(s string, i int, before bool) bool {
	if i < 0 || i >= len(s) {
		return true
	}
	c := s[i]
	if isWord(c) || c == '<' && before {
		return false
	}
	if c == '.' {
		// "host." at the end of a sentence is fine; "x.host" or "host.lan" is a longer name
		if before {
			return false
		}
		return i+1 >= len(s) || !isWord(s[i+1])
	}
	return true
}

func isWord(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_'
}
