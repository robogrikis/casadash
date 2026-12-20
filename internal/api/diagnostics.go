package api

import (
	"bufio"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/robogrikis/casadash/internal/diag"
	"github.com/robogrikis/casadash/internal/health"
	"github.com/robogrikis/casadash/internal/hoststats"
	"github.com/robogrikis/casadash/internal/plugins"
)

// The diagnostics report: what a bug report needs (versions, memory, how
// plugins run, errors, recent log lines) without what it must not contain.
// Names of tiles, groups and widgets are left out; addresses, emails and
// secrets in every text are replaced by placeholders (see diag.Redactor).

type diagReport struct {
	About     string        `json:"about"`
	Generated time.Time     `json:"generated"`
	CasaDash  diagApp       `json:"casadash"`
	Machine   diagMachine   `json:"machine"`
	Process   diagProcess   `json:"process"`
	Dashboard diagDashboard `json:"dashboard"`
	Docker    []diagDocker  `json:"docker"`
	Plugins   []diagPlugin  `json:"plugins"`
	Widgets   []diagWidget  `json:"widgets"`
	// Connections: kinds and what is set, never names, addresses or secrets
	Connections []diagConn   `json:"connections"`
	Health      []diagHealth `json:"health"`
	Log         []string     `json:"log"`
}

type diagApp struct {
	Version     string    `json:"version"`
	Go          string    `json:"go"`
	OS          string    `json:"os"`
	Started     time.Time `json:"started"`
	UptimeSec   int64     `json:"uptimeSec"`
	InContainer bool      `json:"inContainer"`
	DBBytes     int64     `json:"dbBytes"`
	UploadBytes int64     `json:"uploadBytes"`
	CodeBytes   int64     `json:"pluginCodeBytes"`
}

type diagMachine struct {
	CPUCores   int     `json:"cpuCores"`
	CPUPercent float64 `json:"cpuPercent"`
	Load1      float64 `json:"load1"`
	MemTotal   uint64  `json:"memTotal"`
	MemUsed    uint64  `json:"memUsed"`
	DiskTotal  uint64  `json:"diskTotal"`
	DiskUsed   uint64  `json:"diskUsed"`
	UptimeSec  int64   `json:"uptimeSec"`
}

type diagProcess struct {
	RSS        uint64 `json:"rssBytes"`
	PeakRSS    uint64 `json:"peakRssBytes"`
	GoHeap     uint64 `json:"goHeapBytes"`
	GoSys      uint64 `json:"goSysBytes"`
	GC         uint32 `json:"gcRuns"`
	Goroutines int    `json:"goroutines"`
	GOMAXPROCS int    `json:"gomaxprocs"`
}

type diagDashboard struct {
	Pages        int    `json:"pages"`
	PublicPages  int    `json:"publicPages"`
	PrivateTiles int    `json:"privateTiles"`
	Groups       int    `json:"groups"`
	Tiles        int    `json:"tiles"`
	HealthChecks int    `json:"healthChecks"`
	Theme        string `json:"theme"`
	HostWidget   bool   `json:"hostWidget"`
	DockerWidget bool   `json:"dockerWidget"`
	Public       bool   `json:"publicWidgets"`
	Wallpaper    string `json:"wallpaper"` // none | upload | url
	APITokens    int    `json:"apiTokens"` // how many; never the tokens
}

type diagDocker struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"` // agent | socket
	URL      string `json:"url"`
	HasToken bool   `json:"hasToken"`
}

type diagPlugin struct {
	ID      string `json:"id"`
	Version string `json:"version"`
	Kind    string `json:"kind"`   // native | code | no-code
	Source  string `json:"source"` // built in | bundled | url
	Missing bool   `json:"missing,omitempty"`
}

type diagWidget struct {
	ID       string            `json:"id"`
	Plugin   string            `json:"plugin"`
	Enabled  bool              `json:"enabled"`
	Private  bool              `json:"private,omitempty"`
	Every    string            `json:"every,omitempty"`
	Settings map[string]string `json:"settings"`
	// Connection: the id of the connection it uses (settings include it)
	Connection string            `json:"connection,omitempty"`
	Runs       *plugins.RunStats `json:"runs,omitempty"`
}

type diagConn struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`
	URL      string `json:"url"`
	External string `json:"externalUrl"`
	Secrets  int    `json:"secrets"`
	App      bool   `json:"app,omitempty"`
	Widgets  int    `json:"widgets"`
}

type diagHealth struct {
	Tile      int64  `json:"tile"`
	Up        bool   `json:"up"`
	Code      int    `json:"code,omitempty"`
	LatencyMs int64  `json:"latencyMs"`
	Error     string `json:"error,omitempty"`
}

func (s *Server) handleDiagnostics(w http.ResponseWriter, r *http.Request) {
	rep := s.diagnostics(r)
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="casadash-diagnostics-%s.json"`, time.Now().Format("2006-01-02")))
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, rep)
}

func (s *Server) diagnostics(r *http.Request) diagReport {
	ctx := r.Context()
	st := s.loadSettings(ctx)
	ps := s.loadPlugins(ctx)
	tiles, _ := s.store.Tiles(ctx)
	groups, _ := s.store.Layout(ctx)
	var host hoststats.Stats
	if s.host != nil {
		host = s.host.Read()
	}

	red := s.redactor(r)

	rep := diagReport{
		About:     "CasaDash diagnostics. Names are left out, and addresses, emails, passwords and keys are replaced by placeholders such as <host-1>. Please check it before you share it.",
		Generated: time.Now().UTC(),
		Docker:    []diagDocker{}, Plugins: []diagPlugin{}, Widgets: []diagWidget{}, Health: []diagHealth{}, Log: []string{},
	}

	// app and machine
	rep.CasaDash = diagApp{
		Version: s.version, Go: runtime.Version(), OS: runtime.GOOS + "/" + runtime.GOARCH,
		Started: s.started.UTC(), UptimeSec: int64(time.Since(s.started).Seconds()),
		InContainer: exists("/.dockerenv") || exists("/run/.containerenv"),
		DBBytes:     fileSize(filepath.Join(s.dataDir, "casadash.db")) + fileSize(filepath.Join(s.dataDir, "casadash.db-wal")),
		UploadBytes: dirSize(s.uploadDir),
		CodeBytes:   dirSize(s.codeDir),
	}
	rep.Machine = diagMachine{
		CPUCores: host.CPUCores, CPUPercent: host.CPUPercent, Load1: host.Load1,
		MemTotal: host.MemTotal, MemUsed: host.MemUsed, DiskTotal: host.DiskTotal, DiskUsed: host.DiskUsed,
		UptimeSec: int64(host.Uptime),
	}
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	rss, peak := procMem()
	rep.Process = diagProcess{RSS: rss, PeakRSS: peak, GoHeap: ms.HeapAlloc, GoSys: ms.Sys, GC: ms.NumGC,
		Goroutines: runtime.NumGoroutine(), GOMAXPROCS: runtime.GOMAXPROCS(0)}

	// dashboard (counts and switches only)
	rep.Dashboard = diagDashboard{Groups: len(groups), Tiles: len(tiles), Theme: st.Appearance.Theme,
		HostWidget: st.Widgets.Host, DockerWidget: st.Widgets.Docker, Public: st.Widgets.Public, Wallpaper: "none"}
	for _, t := range tiles {
		if t.Ping {
			rep.Dashboard.HealthChecks++
		}
		if t.Private {
			rep.Dashboard.PrivateTiles++
		}
	}
	if toks, err := s.store.Tokens(ctx); err == nil {
		rep.Dashboard.APITokens = len(toks)
	}
	if pages, err := s.store.Pages(ctx); err == nil {
		rep.Dashboard.Pages = len(pages)
		for _, p := range pages {
			if p.Public {
				rep.Dashboard.PublicPages++
			}
		}
	}
	switch wp := st.Appearance.Wallpaper; {
	case strings.HasPrefix(wp, "/uploads/"):
		rep.Dashboard.Wallpaper = "upload"
	case wp != "":
		rep.Dashboard.Wallpaper = "url"
	}
	for _, d := range st.Docker {
		kind := "agent"
		if strings.HasPrefix(d.URL, "unix:") {
			kind = "socket"
		}
		rep.Docker = append(rep.Docker, diagDocker{ID: d.ID, Kind: kind, URL: red.Clean(d.URL), HasToken: d.Token != "" || d.HasToken})
	}

	// plugins and widgets
	for _, p := range ps.Installed {
		dp := diagPlugin{ID: p.ID, Source: "other repository or link", Missing: p.Manifest == nil}
		switch {
		case p.Source == sourceNative:
			dp.Source = "built in"
		case s.verified(p.Source):
			dp.Source = "official repository"
		}
		if m := s.manifestFor(ps, p.ID); m != nil {
			dp.Version, dp.Kind, dp.Missing = m.Version, pluginKind(m), false
		}
		rep.Plugins = append(rep.Plugins, dp)
	}
	stats := s.plugEng.Stats()
	for _, wd := range ps.Widgets {
		dw := diagWidget{ID: wd.ID, Plugin: wd.Plugin, Enabled: wd.Enabled, Private: wd.Private, Settings: map[string]string{}, Connection: wd.Connection}
		m := s.manifestFor(ps, wd.Plugin)
		if m != nil {
			if d, err := m.Every(); err == nil {
				dw.Every = d.String()
			}
			for _, f := range m.Settings {
				dw.Settings[f.Key] = diagSetting(f, s.effective(ps, wd)[f.Key])
			}
		}
		if rs, ok := stats[wd.ID]; ok {
			rs.LastError = red.Clean(rs.LastError)
			rs.LastRun, rs.NextRun = rs.LastRun.UTC(), rs.NextRun.UTC()
			dw.Runs = &rs
		}
		rep.Widgets = append(rep.Widgets, dw)
	}
	rep.Connections = []diagConn{}
	for _, c := range ps.Connections {
		dc := diagConn{ID: c.ID, Kind: c.Kind, URL: diagSetting(plugins.Field{Type: "url"}, c.URL),
			External: diagSetting(plugins.Field{Type: "url"}, c.ExternalURL), App: c.Tile != 0}
		for _, v := range c.Secrets {
			if v != "" {
				dc.Secrets++
			}
		}
		for _, wd := range ps.Widgets {
			if wd.Connection == c.ID {
				dc.Widgets++
			}
		}
		rep.Connections = append(rep.Connections, dc)
	}

	// health checks
	var res map[int64]health.Result
	if s.pinger != nil {
		res = s.pinger.Results()
	}
	ids := make([]int64, 0, len(res))
	for id := range res {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for _, id := range ids {
		h := res[id]
		rep.Health = append(rep.Health, diagHealth{Tile: id, Up: h.Up, Code: h.Code, LatencyMs: h.LatencyMs, Error: red.Clean(h.Error)})
	}

	if s.logs != nil {
		for _, l := range s.logs.Lines() {
			rep.Log = append(rep.Log, red.Clean(l))
		}
	}
	return rep
}

func pluginKind(m *plugins.Manifest) string {
	switch {
	case m.Native:
		return "native"
	case m.Code != nil:
		return "sandboxed"
	}
	return "light"
}

// diagSetting shows a setting without revealing what the user typed:
// switches, numbers and choices as they are, everything else as set/empty.
func diagSetting(f plugins.Field, v any) string {
	if v == nil || v == "" {
		return "(empty)"
	}
	switch f.Type {
	case "bool", "number", "select":
		return fmt.Sprint(v)
	}
	return "(set)"
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func fileSize(p string) int64 {
	if fi, err := os.Stat(p); err == nil {
		return fi.Size()
	}
	return 0
}

func dirSize(dir string) int64 {
	var n int64
	_ = filepath.WalkDir(dir, func(_ string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if fi, err := d.Info(); err == nil {
				n += fi.Size()
			}
		}
		return nil
	})
	return n
}

// procMem reads this process's resident and peak memory (Linux).
func procMem() (rss, peak uint64) {
	f, err := os.Open("/proc/self/status")
	if err != nil {
		return 0, 0
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), ":")
		if !ok {
			continue
		}
		fields := strings.Fields(v)
		if len(fields) == 0 {
			continue
		}
		kb, _ := strconv.ParseUint(fields[0], 10, 64)
		switch k {
		case "VmRSS":
			rss = kb * 1024
		case "VmHWM":
			peak = kb * 1024
		}
	}
	return rss, peak
}

// redactor knows every address and secret of this dashboard: the
// diagnostics report and bug reports pass text through it.
func (s *Server) redactor(r *http.Request) *diag.Redactor {
	ctx := r.Context()
	st := s.loadSettings(ctx)
	ps := s.loadPlugins(ctx)
	tiles, _ := s.store.Tiles(ctx)
	var host hoststats.Stats
	if s.host != nil {
		host = s.host.Read()
	}
	// Everything the user typed that can name a machine is an address to
	// hide; everything secret is a value to hide.
	red := diag.NewRedactor()
	red.Address(r.Host)
	red.Address(host.Hostname)
	if h, err := os.Hostname(); err == nil {
		red.Address(h)
	}
	for _, t := range tiles {
		red.Address(t.URL)
		red.Address(t.StatusURL)
	}
	for _, d := range st.Docker {
		red.Address(d.URL)
		red.Address(d.HostAddr)
		red.Address(d.ManageURL)
		red.Secret(d.Token)
	}
	for _, d := range st.Notify.Dests {
		red.Secret(d.URL) // webhook addresses carry their key
		red.Secret(d.Token)
	}
	if st.Pulse != nil {
		red.Address(st.Pulse.URL)
		red.Secret(st.Pulse.Token)
	}
	for _, a := range widgetAddresses(s.loadPlugins(ctx)) {
		red.Address(a)
	}
	// sign-in (signin.go): the provider and the client secret; user names
	// can be email addresses
	si := s.loadSignIn(ctx)
	red.Address(si.OIDC.Issuer)
	red.Address(si.OIDC.PublicURL)
	red.Address(si.Proxy.LogoutURL)
	red.Secret(si.OIDC.ClientSecret)
	red.Secret(si.OIDC.ClientID)
	if us, err := s.store.Users(ctx); err == nil {
		for _, u := range us {
			if len(u.Name) >= 3 && u.Name != "admin" {
				red.Secret(u.Name)
			}
			if len(u.DisplayName) >= 3 {
				red.Secret(u.DisplayName)
			}
		}
	}
	red.Address(st.Appearance.Wallpaper)
	red.Address(st.Appearance.Fallback)
	if pages, err := s.store.Pages(ctx); err == nil {
		for _, p := range pages {
			if l := lookOf(p); l.Wallpaper != nil {
				red.Address(*l.Wallpaper)
			}
			if l := lookOf(p); l.Fallback != nil {
				red.Address(*l.Fallback)
			}
		}
	}
	red.Address(st.Appearance.Logo)
	if len(st.Weather.Place) >= 3 {
		red.Secret(st.Weather.Place) // where you live
	}
	red.Address(st.Search.Provider)
	for _, e := range st.Search.Engines {
		red.Address(strings.ReplaceAll(e.URL, "%s", "x")) // a search engine on the LAN, such as SearXNG
	}
	for _, p := range ps.Installed {
		red.Address(p.Source)
	}
	for _, p := range append(s.natives[:len(s.natives):len(s.natives)], s.legacy...) {
		if p.Manifest != nil {
			for _, h := range p.Manifest.Permissions.Hosts {
				red.Keep(h)
			}
		}
	}
	for _, wd := range ps.Widgets {
		m := s.manifestFor(ps, wd.Plugin)
		if m == nil {
			continue
		}
		for _, h := range m.Permissions.Hosts {
			red.Keep(h)
		}
		eff := s.effective(ps, wd)
		for _, f := range m.Settings {
			v, _ := eff[f.Key].(string)
			switch f.Type {
			case "secret":
				red.Secret(v)
			case "url", "text":
				red.Address(v)
			}
		}
	}

	for _, c := range ps.Connections {
		red.Address(c.URL)
		red.Address(c.ExternalURL)
		for _, v := range c.Secrets {
			red.Secret(v)
		}
		for _, v := range c.Values {
			if t, ok := v.(string); ok {
				red.Address(t)
			}
		}
	}
	return red
}
