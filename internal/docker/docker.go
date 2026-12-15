// Package docker is a minimal Docker Engine API client: list containers and start/stop/restart.
// Point it at a CasaDash agent (http://host:9380 + token) on remote hosts, or at a local socket.
package docker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
)

type Container struct {
	ID      string            `json:"id"`
	Name    string            `json:"name"`
	Image   string            `json:"image"`
	State   string            `json:"state"`  // running, exited, ...
	Status  string            `json:"status"` // "Up 3 hours (healthy)"
	Created int64             `json:"created"`
	Project string            `json:"project,omitempty"` // compose project (= stack)
	Ports   []Port            `json:"ports"`
	Labels  map[string]string `json:"-"`
}

type Port struct {
	Private int    `json:"private"`
	Public  int    `json:"public"`
	Type    string `json:"type"`
}

type Client struct {
	base  string
	token string
	http  *http.Client
}

var idRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)

// New accepts unix:///var/run/docker.sock, tcp://host:port or http(s)://host:port.
// token, if set, is sent as a bearer token (required by the CasaDash agent).
func New(endpoint, token string) (*Client, error) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return nil, err
	}
	tr := &http.Transport{MaxIdleConns: 4, IdleConnTimeout: 60 * time.Second}
	c := &Client{token: token, http: &http.Client{Transport: tr, Timeout: 20 * time.Second}}
	switch u.Scheme {
	case "unix":
		path := u.Path
		tr.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", path)
		}
		c.base = "http://docker"
	case "tcp", "http":
		c.base = "http://" + u.Host
	case "https":
		c.base = "https://" + u.Host
	default:
		return nil, fmt.Errorf("unsupported docker endpoint scheme %q", u.Scheme)
	}
	return c, nil
}

type apiContainer struct {
	ID      string            `json:"Id"`
	Names   []string          `json:"Names"`
	Image   string            `json:"Image"`
	State   string            `json:"State"`
	Status  string            `json:"Status"`
	Created int64             `json:"Created"`
	Labels  map[string]string `json:"Labels"`
	Ports   []struct {
		PrivatePort int    `json:"PrivatePort"`
		PublicPort  int    `json:"PublicPort"`
		Type        string `json:"Type"`
	} `json:"Ports"`
}

func (c *Client) List(ctx context.Context) ([]Container, error) {
	var raw []apiContainer
	if err := c.do(ctx, http.MethodGet, "/containers/json?all=1", &raw); err != nil {
		return nil, err
	}
	out := make([]Container, 0, len(raw))
	for _, r := range raw {
		ct := Container{
			ID: r.ID, Image: r.Image, State: r.State, Status: r.Status, Created: r.Created,
			Labels: r.Labels, Project: r.Labels["com.docker.compose.project"], Ports: []Port{},
		}
		if len(r.Names) > 0 {
			ct.Name = strings.TrimPrefix(r.Names[0], "/")
		}
		seen := map[int]bool{}
		for _, p := range r.Ports {
			// Docker lists each port twice for IPv4/IPv6; keep one.
			if p.PublicPort != 0 && seen[p.PublicPort] {
				continue
			}
			seen[p.PublicPort] = true
			ct.Ports = append(ct.Ports, Port{Private: p.PrivatePort, Public: p.PublicPort, Type: p.Type})
		}
		out = append(out, ct)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Project != out[j].Project {
			return out[i].Project < out[j].Project
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

var ErrBadAction = errors.New("unsupported action")

func (c *Client) Action(ctx context.Context, id, action string) error {
	if !idRe.MatchString(id) {
		return errors.New("invalid container id")
	}
	switch action {
	case "start", "stop", "restart":
	default:
		return ErrBadAction
	}
	return c.do(ctx, http.MethodPost, "/containers/"+id+"/"+action, nil)
}

func (c *Client) Ping(ctx context.Context) error {
	return c.do(ctx, http.MethodGet, "/_ping", nil)
}

func (c *Client) do(ctx context.Context, method, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, nil)
	if err != nil {
		return err
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	// 304 = already started/stopped: fine.
	if resp.StatusCode >= 300 && resp.StatusCode != http.StatusNotModified {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		msg := strings.TrimSpace(string(b))
		var e struct{ Message string }
		if json.Unmarshal(b, &e) == nil && e.Message != "" {
			msg = e.Message
		}
		switch resp.StatusCode {
		case http.StatusUnauthorized:
			msg += " (wrong agent token?)"
		case http.StatusForbidden:
			msg += " (blocked by the agent or proxy)"
		}
		return fmt.Errorf("docker %s %s: %d %s", method, path, resp.StatusCode, msg)
	}
	if out != nil {
		return json.NewDecoder(resp.Body).Decode(out)
	}
	return nil
}

// Suggestion is a tile proposed from a running container.
type Suggestion struct {
	Name        string `json:"name"`
	URL         string `json:"url"`
	Icon        string `json:"icon"`
	Description string `json:"description"`
	Group       string `json:"group,omitempty"`
	Container   string `json:"container"`
	Port        int    `json:"port,omitempty"` // the published port it links to
}

// Suggest builds tile suggestions from labels (homepage.* compatible) or
// published ports: one per published TCP port, so a container with a web UI
// and an API port offers both (the admin dismisses what they don't want).
// hostAddr is how the browser reaches this docker host, e.g. "192.168.1.50".
func Suggest(cs []Container, hostAddr string) []Suggestion {
	var out []Suggestion
	for _, c := range cs {
		if c.State != "running" {
			continue
		}
		l := c.Labels
		if href := l["homepage.href"]; href != "" {
			out = append(out, Suggestion{
				Name:        firstNonEmpty(l["homepage.name"], c.Name),
				URL:         href,
				Icon:        firstNonEmpty(l["homepage.icon"], guessIcon(c)),
				Description: l["homepage.description"],
				Group:       l["homepage.group"],
				Container:   c.Name,
			})
			continue
		}
		if hostAddr == "" || ownImage(c.Image) {
			continue // CasaDash's own agent has no web page
		}
		var ports []Port
		for _, p := range c.Ports {
			if p.Public != 0 && p.Type == "tcp" && !notWeb[p.Private] && !notWeb[p.Public] {
				ports = append(ports, p)
			}
		}
		sort.Slice(ports, func(i, j int) bool { return ports[i].Public < ports[j].Public })
		for i, p := range ports {
			scheme := "http"
			if p.Private == 443 || p.Private == 8443 || p.Public == 443 {
				scheme = "https"
			}
			name := prettyName(c)
			if i > 0 {
				name = fmt.Sprintf("%s :%d", name, p.Public)
			}
			out = append(out, Suggestion{
				Name:      name,
				URL:       fmt.Sprintf("%s://%s:%d", scheme, hostAddr, p.Public),
				Icon:      guessIcon(c),
				Container: c.Name,
				Port:      p.Public,
			})
		}
	}
	return out
}

// notWeb: well-known ports that never serve a web page (file sharing,
// mail, databases, torrents, DNS, SSH...), so they aren't offered as apps.
var notWeb = map[int]bool{
	21: true, 22: true, 23: true, 25: true, 53: true, 110: true, 139: true, 143: true, 445: true, 465: true,
	587: true, 993: true, 995: true, 1883: true, 3306: true, 5432: true, 6379: true, 6881: true, 8883: true,
	9380: true, 27017: true, 51413: true,
}

// ownImage: a CasaDash image (the dashboard or its Docker agent).
func ownImage(img string) bool {
	img = strings.ToLower(img)
	if i := strings.LastIndex(img, ":"); i > strings.LastIndex(img, "/") {
		img = img[:i]
	}
	return strings.HasSuffix(img, "robogrikis/casadash")
}

func guessIcon(c Container) string {
	img := c.Image
	if i := strings.LastIndex(img, "/"); i >= 0 {
		img = img[i+1:]
	}
	if i := strings.IndexAny(img, ":@"); i >= 0 {
		img = img[:i]
	}
	return img
}

func prettyName(c Container) string {
	n := c.Name
	if c.Project != "" {
		n = strings.TrimPrefix(n, c.Project+"-")
		n = strings.TrimSuffix(n, "-1")
		if n == "" {
			n = c.Project
		}
	}
	if n == "" {
		return n
	}
	return strings.ToUpper(n[:1]) + n[1:]
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}
