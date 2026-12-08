package api

import (
	"context"
	"net/url"
	"strings"
	"time"
	_ "time/tzdata" // validate time zones even in minimal images
)

type Settings struct {
	Title      string           `json:"title"`
	Appearance Appearance       `json:"appearance"`
	Widgets    Widgets          `json:"widgets"`
	Search     Search           `json:"search"`
	Pulse      PulseConfig      `json:"pulse"`
	Docker     []DockerEndpoint `json:"docker"`
}

type Appearance struct {
	Wallpaper    string `json:"wallpaper"` // URL or /uploads/...
	Blur         int    `json:"blur"`      // px
	Dim          int    `json:"dim"`       // 0..90 %
	Accent       string `json:"accent"`
	Theme        string `json:"theme"`    // dark | light
	TileSize     string `json:"tileSize"` // s | m | l
	Descriptions bool   `json:"descriptions"`
	Clock        bool   `json:"clock"`
	Greeting     string `json:"greeting"`
	TimeZone     string `json:"timeZone"`   // IANA name, "" = the browser's
	TimeFormat   string `json:"timeFormat"` // 24h | 12h | "" = locale default
	Seconds      bool   `json:"seconds"`
	DateFormat   string `json:"dateFormat"`  // long | short | iso | dmy | mdy | custom | none
	DateCustom   string `json:"dateCustom"`  // tokens: YYYY MM DD dddd ddd MMMM MMM D M
	VideoPaused  bool   `json:"videoPaused"` // video wallpaper: show the first frame only
}

type Widgets struct {
	Host   bool `json:"host"`
	Pulse  bool `json:"pulse"`
	Docker bool `json:"docker"`
	Public bool `json:"public"` // show host/Proxmox stats without login
}

type Search struct {
	Enabled  bool   `json:"enabled"`
	Provider string `json:"provider"` // URL with {q}
}

type PulseConfig struct {
	URL      string `json:"url"`
	Token    string `json:"token,omitempty"`
	HasToken bool   `json:"hasToken"`
	Insecure bool   `json:"insecure"`
}

type DockerEndpoint struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	URL      string `json:"url"` // http://docker-host:9380 (CasaDash agent) or unix:///var/run/docker.sock
	Token    string `json:"token,omitempty"`
	HasToken bool   `json:"hasToken"`
	HostAddr string `json:"hostAddr"` // address browsers use for port links
	// ManageURL optionally links to a web UI that manages this host's stacks
	// (Dockge, Portainer, ...). "{stack}" in it is replaced per compose stack.
	ManageURL string `json:"manageUrl"`
	// LegacyDockgeURL is the field used by early test builds; migrated to ManageURL on load.
	LegacyDockgeURL string `json:"dockgeUrl,omitempty"`
}

const tokenMask = "••••••••"

func defaultSettings() Settings {
	return Settings{
		Title: "CasaDash",
		Appearance: Appearance{
			Wallpaper:    "",
			Blur:         0,
			Dim:          25,
			Accent:       "#4f8cff",
			Theme:        "dark",
			TileSize:     "m",
			Descriptions: true,
			Clock:        true,
			DateFormat:   "long",
		},
		Widgets: Widgets{Host: true, Pulse: false, Docker: false, Public: true},
		Search:  Search{Enabled: true, Provider: "https://duckduckgo.com/?q={q}"},
		Docker:  []DockerEndpoint{},
	}
}

func (s *Server) loadSettings(ctx context.Context) Settings {
	st := defaultSettings()
	_, _ = s.store.GetJSON(ctx, "settings", &st)
	if st.Docker == nil {
		st.Docker = []DockerEndpoint{}
	}
	st.migrate()
	return st
}

// migrate upgrades settings saved by older versions.
func (st *Settings) migrate() {
	for i := range st.Docker {
		d := &st.Docker[i]
		if d.ManageURL == "" && d.LegacyDockgeURL != "" {
			// old "Dockge URL": the panel linked each stack to <url>/compose/<stack>
			d.ManageURL = strings.TrimRight(strings.TrimSpace(d.LegacyDockgeURL), "/") + "/compose/{stack}"
		}
		d.LegacyDockgeURL = ""
	}
}

// webURL keeps only http(s) links (no javascript: or data: in hrefs).
func webURL(raw string) string {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(strings.ReplaceAll(raw, "{stack}", "x"))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || len(raw) > 500 {
		return ""
	}
	return raw
}

// public is what anonymous visitors get: no secrets and no internal addresses.
func (st Settings) public() Settings {
	st.Pulse.HasToken = st.Pulse.Token != ""
	st.Pulse.Token = ""
	st.Docker = []DockerEndpoint{}
	return st
}

// admin masks secrets so the UI knows a token is set without seeing it.
func (st Settings) admin() Settings {
	st.Pulse.HasToken = st.Pulse.Token != ""
	if st.Pulse.Token != "" {
		st.Pulse.Token = tokenMask
	}
	eps := make([]DockerEndpoint, len(st.Docker))
	for i, d := range st.Docker {
		d.HasToken = d.Token != ""
		if d.Token != "" {
			d.Token = tokenMask
		}
		eps[i] = d
	}
	st.Docker = eps
	return st
}

func (st *Settings) normalize(prev Settings) {
	// Keep the stored token unless a new one was typed.
	if st.Pulse.Token == tokenMask {
		st.Pulse.Token = prev.Pulse.Token
	}
	st.Pulse.URL = strings.TrimRight(strings.TrimSpace(st.Pulse.URL), "/")
	st.Appearance.Blur = clamp(st.Appearance.Blur, 0, 40)
	st.Appearance.Dim = clamp(st.Appearance.Dim, 0, 90)
	switch st.Appearance.TileSize {
	case "s", "m", "l":
	default:
		st.Appearance.TileSize = "m"
	}
	ap := &st.Appearance
	ap.TimeZone = strings.TrimSpace(ap.TimeZone)
	if ap.TimeZone != "" {
		if _, err := time.LoadLocation(ap.TimeZone); err != nil || len(ap.TimeZone) > 64 {
			ap.TimeZone = ""
		}
	}
	switch ap.TimeFormat {
	case "24h", "12h":
	default:
		ap.TimeFormat = ""
	}
	switch ap.DateFormat {
	case "long", "short", "iso", "dmy", "mdy", "custom", "none":
	default:
		ap.DateFormat = "long"
	}
	if len(ap.DateCustom) > 40 {
		ap.DateCustom = ap.DateCustom[:40]
	}
	if st.Appearance.Theme != "light" {
		st.Appearance.Theme = "dark"
	}
	if st.Docker == nil {
		st.Docker = []DockerEndpoint{}
	}
	st.migrate()
	prevTok := map[string]string{}
	for _, d := range prev.Docker {
		prevTok[d.ID] = d.Token
	}
	for i := range st.Docker {
		d := &st.Docker[i]
		d.URL = strings.TrimSpace(d.URL)
		d.Token = strings.TrimSpace(d.Token)
		if d.Token == tokenMask {
			d.Token = prevTok[d.ID]
		}
		d.HasToken = false
		d.ManageURL = webURL(d.ManageURL)
		if d.ID == "" {
			d.ID = slug(d.Name, i)
		}
	}
}

func slug(name string, i int) string {
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else if b.Len() > 0 {
			b.WriteByte('-')
		}
	}
	s := strings.Trim(b.String(), "-")
	if s == "" {
		s = "docker"
	}
	return s + "-" + string(rune('a'+i%26))
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
