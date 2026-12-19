// Package releases fetches the latest releases of the projects a Releases
// widget tracks: GitHub and Forgejo / Gitea releases (Codeberg is a
// Forgejo), Docker Hub and GHCR image tags. One shared, cached fetch per
// repository serves every widget and user.
package releases

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// Providers.
const (
	GitHub  = "github"
	Forgejo = "forgejo" // also Gitea and Codeberg: the same API
	Docker  = "dockerhub"
	GHCR    = "ghcr"
)

// MaxProjects is the most projects one widget tracks.
const MaxProjects = 50

// Project is one tracked repository or image.
type Project struct {
	Provider string `json:"provider"`
	Repo     string `json:"repo"`           // owner/name; Docker Hub: name (official image) or namespace/name
	Base     string `json:"base,omitempty"` // Forgejo / Gitea: the server, e.g. https://codeberg.org
	Name     string `json:"name,omitempty"` // shown instead of the repository
	Icon     string `json:"icon,omitempty"` // icon name, /uploads/... or an image address; default: the repository's name
	Filter   string `json:"filter,omitempty"`
	Pre      bool   `json:"pre,omitempty"`       // include pre-releases
	Install  string `json:"installed,omitempty"` // the version that runs here, typed
	// Container: a Docker container whose image tag is the version that runs here
	Container string `json:"container,omitempty"`
}

var (
	repoRe      = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,100}/[A-Za-z0-9_.-]{1,100}$`)
	dockerRepo  = regexp.MustCompile(`^([a-z0-9][a-z0-9_.-]{0,99}/)?[a-z0-9][a-z0-9_.-]{0,127}$`)
	ghcrRepo    = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,100}(/[A-Za-z0-9_.-]{1,100}){1,3}$`)
	containerRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)
	// the same icons as Links widgets and app tiles: a name, /uploads/... or an image address
	iconRef = regexp.MustCompile(`^([a-z0-9][a-z0-9._-]{0,90}|/uploads/[A-Za-z0-9._-]{1,120}|https?://[^\s"'<>\\]{1,500})$`)
)

// Key names the source a project reads (the shared cache and the per-user
// viewed state use it): provider, server and repository.
func (p Project) Key() string {
	switch p.Provider {
	case Forgejo:
		return Forgejo + ":" + strings.TrimRight(strings.ToLower(p.Base), "/") + "/" + strings.ToLower(p.Repo)
	case Docker:
		return Docker + ":" + dockerPath(p.Repo)
	}
	return p.Provider + ":" + strings.ToLower(p.Repo)
}

// Title is what the widget shows for the project.
func (p Project) Title() string {
	if p.Name != "" {
		return p.Name
	}
	return p.Repo
}

// IconName: the icon to show; by default the repository's own name, which
// CasaDash's icon lookup knows for most self-hosted apps.
func (p Project) IconName() string {
	if p.Icon != "" {
		return p.Icon
	}
	r := p.Repo
	if i := strings.LastIndexByte(r, '/'); i >= 0 {
		r = r[i+1:]
	}
	return strings.ToLower(r)
}

// Page is the project's own page.
func (p Project) Page() string {
	switch p.Provider {
	case GitHub:
		return "https://github.com/" + p.Repo
	case Forgejo:
		return strings.TrimRight(p.Base, "/") + "/" + p.Repo
	case Docker:
		if path := dockerPath(p.Repo); strings.HasPrefix(path, "library/") {
			return "https://hub.docker.com/_/" + strings.TrimPrefix(path, "library/")
		} else {
			return "https://hub.docker.com/r/" + path
		}
	case GHCR:
		return "https://ghcr.io/" + p.Repo
	}
	return ""
}

func dockerPath(repo string) string {
	repo = strings.ToLower(repo)
	if !strings.Contains(repo, "/") {
		return "library/" + repo
	}
	return repo
}

// Host is the address the project is fetched from.
func (p Project) Host() string {
	switch p.Provider {
	case GitHub:
		return "api.github.com"
	case Forgejo:
		if u, err := url.Parse(p.Base); err == nil {
			return u.Host
		}
	case Docker:
		return "hub.docker.com"
	case GHCR:
		return "ghcr.io"
	}
	return ""
}

// Clean checks a widget's "projects" setting and returns it in its stored
// form: a list of objects with only known, checked fields.
func Clean(v any) ([]any, error) {
	list, ok := v.([]any)
	if !ok {
		if v == nil {
			return []any{}, nil
		}
		return nil, errors.New("must be a list")
	}
	if len(list) > MaxProjects {
		return nil, fmt.Errorf("at most %d projects", MaxProjects)
	}
	out := make([]any, 0, len(list))
	seen := map[string]bool{}
	for i, it := range list {
		m, ok := it.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("project %d is not an object", i+1)
		}
		p, err := cleanOne(m)
		if err != nil {
			return nil, fmt.Errorf("project %d: %w", i+1, err)
		}
		k := p.Key() + "\x00" + p.Filter + fmt.Sprint(p.Pre)
		if seen[k] {
			continue // the same project twice
		}
		seen[k] = true
		out = append(out, p.stored())
	}
	return out, nil
}

func str(m map[string]any, k string) string {
	s, _ := m[k].(string)
	return strings.TrimSpace(s)
}

func cleanOne(m map[string]any) (Project, error) {
	p := Project{Provider: str(m, "provider"), Repo: strings.Trim(str(m, "repo"), "/"), Base: str(m, "base"),
		Name: str(m, "name"), Icon: str(m, "icon"), Filter: str(m, "filter"), Install: str(m, "installed"), Container: str(m, "container")}
	p.Pre, _ = m["pre"].(bool)
	if p.Provider == "" {
		p.Provider = GitHub
	}
	// a pasted address: https://github.com/owner/name, https://codeberg.org/owner/name, ...
	if u, err := url.Parse(p.Repo); err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != "" {
		path := strings.Trim(u.Path, "/")
		switch strings.ToLower(u.Host) {
		case "github.com", "www.github.com":
			p.Provider, p.Repo = GitHub, firstParts(path, 2)
		case "hub.docker.com":
			path = strings.TrimPrefix(strings.TrimPrefix(path, "r/"), "_/")
			p.Provider, p.Repo = Docker, firstParts(path, 2)
		case "ghcr.io":
			p.Provider, p.Repo = GHCR, path
		default:
			p.Provider, p.Repo = Forgejo, firstParts(path, 2)
			p.Base = u.Scheme + "://" + u.Host
		}
	}
	switch p.Provider {
	case GitHub:
		p.Base = ""
		if !repoRe.MatchString(p.Repo) {
			return p, errors.New("give the repository as owner/name, for example jellyfin/jellyfin")
		}
	case Forgejo:
		if p.Base == "" {
			p.Base = "https://codeberg.org"
		}
		u, err := url.Parse(p.Base)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || len(p.Base) > 200 {
			return p, errors.New("the server must be an http(s) address, for example https://codeberg.org")
		}
		p.Base = u.Scheme + "://" + u.Host + strings.TrimRight(u.Path, "/")
		if !repoRe.MatchString(p.Repo) {
			return p, errors.New("give the repository as owner/name")
		}
	case Docker:
		p.Base = ""
		p.Repo = strings.ToLower(p.Repo)
		if !dockerRepo.MatchString(p.Repo) {
			return p, errors.New("give the image as name or namespace/name, for example nginx or jellyfin/jellyfin")
		}
	case GHCR:
		p.Base = ""
		p.Repo = strings.ToLower(strings.TrimPrefix(p.Repo, "ghcr.io/"))
		if !ghcrRepo.MatchString(p.Repo) {
			return p, errors.New("give the image as owner/name, for example home-assistant/home-assistant")
		}
	default:
		return p, errors.New("unknown provider " + p.Provider)
	}
	if len([]rune(p.Name)) > 60 {
		return p, errors.New("the name is too long")
	}
	if !strings.Contains(p.Icon, "/") {
		p.Icon = strings.ToLower(p.Icon)
	}
	if p.Icon != "" && !iconRef.MatchString(p.Icon) {
		return p, errors.New("the icon is an icon name, /uploads/... or an image address")
	}
	if p.Filter != "" {
		if len(p.Filter) > 200 {
			return p, errors.New("the version filter is too long")
		}
		if _, err := regexp.Compile(p.Filter); err != nil {
			return p, errors.New("the version filter is not a valid regular expression")
		}
	}
	if len(p.Install) > 60 {
		return p, errors.New("the installed version is too long")
	}
	if p.Container != "" && !containerRe.MatchString(strings.TrimPrefix(p.Container, "/")) {
		return p, errors.New("the container name has the wrong format")
	}
	p.Container = strings.TrimPrefix(p.Container, "/")
	return p, nil
}

func firstParts(path string, n int) string {
	parts := strings.Split(path, "/")
	if len(parts) > n {
		parts = parts[:n]
	}
	return strings.Join(parts, "/")
}

func (p Project) stored() map[string]any {
	m := map[string]any{"provider": p.Provider, "repo": p.Repo}
	for k, v := range map[string]string{"base": p.Base, "name": p.Name, "icon": p.Icon, "filter": p.Filter, "installed": p.Install, "container": p.Container} {
		if v != "" {
			m[k] = v
		}
	}
	if p.Pre {
		m["pre"] = true
	}
	return m
}

// Projects reads a stored "projects" setting (already cleaned).
func Projects(v any) []Project {
	list, _ := v.([]any)
	out := make([]Project, 0, len(list))
	for _, it := range list {
		m, ok := it.(map[string]any)
		if !ok {
			continue
		}
		p, err := cleanOne(m)
		if err == nil {
			out = append(out, p)
		}
	}
	return out
}
