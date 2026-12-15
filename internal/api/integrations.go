package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"sync"
	"time"

	"github.com/robogrikis/casadash/internal/docker"
)

// ---------- host ----------

func (s *Server) handleHost(w http.ResponseWriter, r *http.Request) {
	if st := s.loadSettings(r.Context()); !st.Widgets.Host || !s.visitorView(r).widget("host") {
		httpErr(w, http.StatusNotFound, "widget disabled")
		return
	}
	writeJSON(w, http.StatusOK, s.host.Read())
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
	writeJSON(w, http.StatusOK, s.dockerSuggestions(ctx, s.tileIndex(ctx)))
}

type dockerSug struct {
	docker.Suggestion
	Endpoint string `json:"endpoint"`
	// Key identifies it for dismissing: endpoint, container and URL
	Key string `json:"key"`
	// the container's image and compose stack, to help sort apps into groups
	Image string `json:"image,omitempty"`
	Stack string `json:"stack,omitempty"`
}

// dockerSuggestions are tiles proposed from running containers that are
// not on the dashboard yet.
func (s *Server) dockerSuggestions(ctx context.Context, onDash func(url, name string) bool) []dockerSug {
	out := []dockerSug{}
	dismissed := s.dismissedDocker(ctx)
	for _, ep := range s.listAll(ctx) {
		for _, sg := range docker.Suggest(ep.Containers, ep.HostAddr) {
			key := "docker|" + ep.Name + "|" + sg.Container + "|" + sg.URL
			if !onDash(sg.URL, sg.Name) && !dismissed[key] {
				d := dockerSug{Suggestion: sg, Endpoint: ep.Name, Key: key}
				for _, c := range ep.Containers {
					if c.Name == sg.Container {
						d.Image, d.Stack = c.Image, c.Project
					}
				}
				out = append(out, d)
			}
		}
	}
	return out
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
	data, err := s.iconList(r.Context())
	if err != nil {
		httpErr(w, http.StatusBadGateway, "icon list unavailable: "+err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	_, _ = w.Write(data)
}

// iconList is the dashboard-icons list (fetched at most once a day).
func (s *Server) iconList(ctx context.Context) ([]byte, error) {
	s.icons.mu.Lock()
	defer s.icons.mu.Unlock()
	if s.icons.data == nil || time.Since(s.icons.fetched) > 24*time.Hour {
		ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		data, err := fetchIcons(ctx)
		if err != nil {
			if s.icons.data == nil {
				return nil, err
			}
		} else {
			s.icons.data, s.icons.fetched = data, time.Now()
		}
	}
	return s.icons.data, nil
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
