package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/robogrikis/casadash/internal/docker"
	"github.com/robogrikis/casadash/internal/pulse"
)

// ---------- host ----------

func (s *Server) handleHost(w http.ResponseWriter, r *http.Request) {
	if st := s.loadSettings(r.Context()); !st.Widgets.Host || !(st.Widgets.Public || s.isAuthed(r)) {
		httpErr(w, http.StatusNotFound, "widget disabled")
		return
	}
	writeJSON(w, http.StatusOK, s.host.Read())
}

// ---------- pulse ----------

func (s *Server) pulseClient(ctx context.Context) (*pulse.Client, error) {
	st := s.loadSettings(ctx)
	if st.Pulse.URL == "" {
		return nil, errors.New("Pulse is not configured")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := st.Pulse.URL + "|" + st.Pulse.Token
	if s.pulseC == nil || s.pulseK != key {
		s.pulseC = pulse.New(st.Pulse.URL, st.Pulse.Token, st.Pulse.Insecure)
		s.pulseK = key
	}
	return s.pulseC, nil
}

// Pulse data is shown to anonymous viewers only when Widgets.Public is on; the token always stays server-side.
func (s *Server) handlePulse(w http.ResponseWriter, r *http.Request) {
	if st := s.loadSettings(r.Context()); !st.Widgets.Pulse || !(st.Widgets.Public || s.isAuthed(r)) {
		httpErr(w, http.StatusNotFound, "widget disabled")
		return
	}
	c, err := s.pulseClient(r.Context())
	if err != nil {
		httpErr(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	d, err := c.Get(r.Context())
	if err != nil {
		httpErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, d)
}

func (s *Server) handleTestPulse(w http.ResponseWriter, r *http.Request) {
	var cfg PulseConfig
	if err := readJSON(r, &cfg); err != nil {
		httpErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if cfg.Token == tokenMask || cfg.Token == "" {
		cfg.Token = s.loadSettings(r.Context()).Pulse.Token
	}
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	c := pulse.New(cfg.URL, cfg.Token, cfg.Insecure)
	d, err := c.Get(ctx)
	if err != nil {
		httpErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"resources": len(d.Resources), "alerts": len(d.Alerts), "counts": d.Counts, "format": d.Format})
}

// handleDebugPulse shows how the live Pulse response is shaped (keys, resource types,
// one trimmed sample per type) to troubleshoot the widget. Admin only.
func (s *Server) handleDebugPulse(w http.ResponseWriter, r *http.Request) {
	c, err := s.pulseClient(r.Context())
	if err != nil {
		httpErr(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	diag, err := c.Diagnose(ctx)
	if err != nil {
		httpErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, diag)
}

// ---------- docker ----------

func (s *Server) dockerClient(ep DockerEndpoint) (*docker.Client, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c, ok := s.docker[ep.ID]; ok {
		return c, nil
	}
	c, err := docker.New(ep.URL, ep.Token)
	if err != nil {
		return nil, err
	}
	s.docker[ep.ID] = c
	return c, nil
}

type endpointContainers struct {
	ID         string             `json:"id"`
	Name       string             `json:"name"`
	ManageURL  string             `json:"manageUrl,omitempty"`
	HostAddr   string             `json:"hostAddr,omitempty"`
	Error      string             `json:"error,omitempty"`
	Containers []docker.Container `json:"containers"`
}

func (s *Server) listAll(ctx context.Context) []endpointContainers {
	st := s.loadSettings(ctx)
	out := make([]endpointContainers, len(st.Docker))
	var wg sync.WaitGroup
	for i, ep := range st.Docker {
		out[i] = endpointContainers{ID: ep.ID, Name: ep.Name, ManageURL: ep.ManageURL, HostAddr: ep.HostAddr, Containers: []docker.Container{}}
		wg.Add(1)
		go func(i int, ep DockerEndpoint) {
			defer wg.Done()
			c, err := s.dockerClient(ep)
			if err == nil {
				var cs []docker.Container
				cs, err = c.List(ctx)
				if err == nil {
					out[i].Containers = cs
				}
			}
			if err != nil {
				out[i].Error = err.Error()
			}
		}(i, ep)
	}
	wg.Wait()
	return out
}

func (s *Server) handleDockerList(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	writeJSON(w, http.StatusOK, s.listAll(ctx))
}

func (s *Server) handleDockerAction(w http.ResponseWriter, r *http.Request) {
	st := s.loadSettings(r.Context())
	epID := r.PathValue("ep")
	for _, ep := range st.Docker {
		if ep.ID != epID {
			continue
		}
		c, err := s.dockerClient(ep)
		if err != nil {
			httpErr(w, http.StatusBadGateway, err.Error())
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
		defer cancel()
		if err := c.Action(ctx, r.PathValue("id"), r.PathValue("action")); err != nil {
			code := http.StatusBadGateway
			if errors.Is(err, docker.ErrBadAction) {
				code = http.StatusBadRequest
			}
			httpErr(w, code, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		return
	}
	httpErr(w, http.StatusNotFound, "unknown docker endpoint")
}

func (s *Server) handleDockerSuggest(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	tiles, _ := s.store.Tiles(ctx)
	have := map[string]bool{}
	for _, t := range tiles {
		have[strings.TrimRight(strings.ToLower(t.URL), "/")] = true
		have["name:"+strings.ToLower(t.Name)] = true
	}
	type sug struct {
		docker.Suggestion
		Endpoint string `json:"endpoint"`
	}
	out := []sug{}
	for _, ep := range s.listAll(ctx) {
		for _, sg := range docker.Suggest(ep.Containers, ep.HostAddr) {
			if have[strings.TrimRight(strings.ToLower(sg.URL), "/")] || have["name:"+strings.ToLower(sg.Name)] {
				continue
			}
			out = append(out, sug{Suggestion: sg, Endpoint: ep.Name})
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleTestDocker(w http.ResponseWriter, r *http.Request) {
	var ep DockerEndpoint
	if err := readJSON(r, &ep); err != nil {
		httpErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if ep.Token == tokenMask || ep.Token == "" {
		for _, d := range s.loadSettings(r.Context()).Docker {
			if d.ID == ep.ID && ep.ID != "" {
				ep.Token = d.Token
			}
		}
	}
	c, err := docker.New(ep.URL, ep.Token)
	if err != nil {
		httpErr(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	cs, err := c.List(ctx)
	if err != nil {
		httpErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"containers": len(cs)})
}

// ---------- icon catalogue (homarr-labs/dashboard-icons) ----------

const iconMetaURL = "https://cdn.jsdelivr.net/gh/homarr-labs/dashboard-icons/metadata.json"

type iconEntry struct {
	Name    string   `json:"n"`
	Base    string   `json:"b"`
	Aliases []string `json:"a,omitempty"`
}

type iconCache struct {
	mu      sync.Mutex
	data    []byte
	fetched time.Time
}

func (s *Server) handleIcons(w http.ResponseWriter, r *http.Request) {
	s.icons.mu.Lock()
	defer s.icons.mu.Unlock()
	if s.icons.data == nil || time.Since(s.icons.fetched) > 24*time.Hour {
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		data, err := fetchIcons(ctx)
		if err != nil {
			if s.icons.data == nil {
				httpErr(w, http.StatusBadGateway, "icon list unavailable: "+err.Error())
				return
			}
		} else {
			s.icons.data, s.icons.fetched = data, time.Now()
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	_, _ = w.Write(s.icons.data)
}

func fetchIcons(ctx context.Context) ([]byte, error) {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, iconMetaURL, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, errors.New(resp.Status)
	}
	var meta map[string]struct {
		Base    string   `json:"base"`
		Aliases []string `json:"aliases"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&meta); err != nil {
		return nil, err
	}
	list := make([]iconEntry, 0, len(meta))
	for n, m := range meta {
		list = append(list, iconEntry{Name: n, Base: m.Base, Aliases: m.Aliases})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
	return json.Marshal(list)
}
