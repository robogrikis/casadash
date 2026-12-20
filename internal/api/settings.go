package api

import (
	"context"
	"net/url"
	"strings"
	"time"
	_ "time/tzdata" // validate time zones even in minimal images
)

type Settings struct {
	Title      string     `json:"title"`
	Appearance Appearance `json:"appearance"`
	Widgets    Widgets    `json:"widgets"`
	Search     Search     `json:"search"`
	Weather    Weather    `json:"weather"`
	// Pulse is the old built-in Pulse widget, read only to move it to the
	// Pulse plugin (see migrate.go).
	Pulse   *PulseConfig     `json:"pulse,omitempty"`
	Docker  []DockerEndpoint `json:"docker"`
	History HistorySettings  `json:"history"`
	Notify  NotifySettings   `json:"notify"` // notify.go
	Apps    AppDefaults      `json:"apps"`
}

// AppDefaults: what new apps start with (the app editor, detected apps
// and AI assistants use it).
type AppDefaults struct {
	HideDown bool `json:"hideDown"` // hide while the health check says it's down
}

// HistorySettings: how long the change history is kept (history.go).
type HistorySettings struct {
	Days int `json:"days"` // 7, 30, 90 or 365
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
	// Fallback is shown instead of a video wallpaper where it can't play, or
	// on a device where video is switched off: image, /uploads/..., gradient.
	Fallback     string `json:"fallback"`
	Brand        bool   `json:"brand"`        // logo and title at the top left
	Logo         string `json:"logo"`         // icon like a tile's; "" = CasaDash's
	ShowGreeting bool   `json:"showGreeting"` // greeting under the clock
	// TileCSS: custom CSS for every app tile (internal/api/tilecss.go); themes carry it
	TileCSS string `json:"tileCss"`
}

// Weather shows the current weather next to the date, from Open-Meteo
// (free, open source, no account). Off until the admin picks a place.
type Weather struct {
	Enabled bool    `json:"enabled"`
	Place   string  `json:"place"` // shown to the admin only
	Lat     float64 `json:"lat"`
	Lon     float64 `json:"lon"`
	Units   string  `json:"units"` // celsius | fahrenheit
}

type Widgets struct {
	Host   bool `json:"host"`
	Pulse  bool `json:"pulse,omitempty"` // old built-in Pulse widget shown (see migrate.go)
	Docker bool `json:"docker"`
	Public bool `json:"public"` // show host/Proxmox stats without login
}

type Search struct {
	Enabled bool `json:"enabled"`
	// Provider is the default engine's address with {q} (search.go keeps it
	// in step); before 0.20 it was the only engine.
	Provider string `json:"provider"`
	// Engines: the web search engines, each with a shortcut (search.go).
	Engines []SearchEngine `json:"engines"`
	Default string         `json:"default"` // the id of the engine Enter uses
}

type PulseConfig struct {
	URL      string `json:"url"`
	Token    string `json:"token,omitempty"`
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
		Title:   "CasaDash",
		History: HistorySettings{Days: 90},
		Notify:  defaultNotify(),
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
			Brand:        true,
			ShowGreeting: true,
		},
		Weather: Weather{Units: "celsius"},
		Widgets: Widgets{Host: true, Docker: false, Public: true},
		Search:  Search{Enabled: true, Provider: "https://duckduckgo.com/?q={q}"}, // engines: search.go
		Docker:  []DockerEndpoint{},
	}
}

func (s *Server) loadSettings(ctx context.Context) Settings {
	st := defaultSettings()
	_, _ = s.store.GetJSON(ctx, "settings", &st)
	if st.Docker == nil {
		st.Docker = []DockerEndpoint{}
	}
	if st.Notify.Dests == nil {
		st.Notify.Dests = []NotifyDest{}
	}
	if st.Notify.HealthSkip == nil {
		st.Notify.HealthSkip = []int64{}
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
	st.Search.migrate()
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

func videoExt(u string) bool {
	u = strings.ToLower(u)
	if i := strings.IndexAny(u, "?#"); i >= 0 {
		u = u[:i]
	}
	for _, e := range []string{".mp4", ".webm", ".mov", ".m4v"} {
		if strings.HasSuffix(u, e) {
			return true
		}
	}
	return false
}

// public is what anonymous visitors get: no secrets and no internal addresses.
func (st Settings) public() Settings {
	st.Pulse = nil
	st.Weather.Place, st.Weather.Lat, st.Weather.Lon = "", 0, 0 // where you live
	st.Docker = []DockerEndpoint{}
	st.Notify = NotifySettings{HealthSkip: []int64{}, Dests: []NotifyDest{}}
	return st
}

// admin masks secrets so the UI knows a token is set without seeing it.
func (st Settings) admin() Settings {
	st.Pulse = nil
	eps := make([]DockerEndpoint, len(st.Docker))
	for i, d := range st.Docker {
		d.HasToken = d.Token != ""
		if d.Token != "" {
			d.Token = tokenMask
		}
		eps[i] = d
	}
	st.Docker = eps
	st.Notify = st.Notify.masked()
	return st
}

func (st *Settings) normalize(prev Settings) {
	st.Pulse, st.Widgets.Pulse = prev.Pulse, prev.Widgets.Pulse // not edited any more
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
	ap.Fallback = strings.TrimSpace(ap.Fallback)
	if len(ap.Fallback) > 500 || videoExt(ap.Fallback) {
		ap.Fallback = "" // the fallback is for when video doesn't play
	}
	if c, err := cleanTileCSS(ap.TileCSS); err == nil {
		ap.TileCSS = c
	} else {
		ap.TileCSS = "" // the API refuses it first; a bad backup loses only this
	}
	ap.Logo = strings.TrimSpace(ap.Logo)
	if len(ap.Logo) > 500 {
		ap.Logo = ""
	}
	wt := &st.Weather
	wt.Place = clip(wt.Place, 80)
	if wt.Lat < -90 || wt.Lat > 90 || wt.Lon < -180 || wt.Lon > 180 || wt.Lat == 0 && wt.Lon == 0 {
		wt.Lat, wt.Lon, wt.Enabled = 0, 0, false // no place picked yet
	}
	if wt.Units != "fahrenheit" {
		wt.Units = "celsius"
	}
	if st.Appearance.Theme != "light" {
		st.Appearance.Theme = "dark"
	}
	if st.Docker == nil {
		st.Docker = []DockerEndpoint{}
	}
	st.Notify.normalize(prev.Notify)
	st.Search.normalize()
	switch st.History.Days {
	case 7, 30, 90, 365:
	default:
		st.History.Days = 90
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
