package api

// Suggested apps: links proposed as tiles, from Docker containers and from
// plugins (Output.suggestions). The admin adds one (it opens the tile
// editor) or dismisses it; dismissed plugin suggestions stay hidden until
// restored. Visitors never see suggestions.

import (
	"bytes"
	"context"
	"encoding/json"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/robogrikis/casadash/internal/plugins"
)

// runOpts are the per-widget parts of a plugin run.
func (s *Server) runOpts(ps pluginState, wd pluginWidget) plugins.RunOpts {
	ip, _ := ps.find(wd.Plugin)
	return plugins.RunOpts{Widget: wd.ID, State: wd.State, LAN: ip.granted("lan")}
}

// editWidget changes one saved widget under widgetMu.
func (s *Server) editWidget(ctx context.Context, id string, fn func(*pluginWidget) bool) (bool, error) {
	s.widgetMu.Lock()
	defer s.widgetMu.Unlock()
	ps := s.loadPlugins(ctx)
	for i := range ps.Widgets {
		if ps.Widgets[i].ID == id {
			if !fn(&ps.Widgets[i]) {
				return true, nil
			}
			return true, s.savePlugins(ctx, ps)
		}
	}
	return false, nil
}

// keepState saves what a plugin wants back next run, when it changed.
func (s *Server) keepState(ctx context.Context, wd pluginWidget, state json.RawMessage) {
	if wd.ID == "" || len(state) == 0 || bytes.Equal(state, wd.State) {
		return
	}
	_, err := s.editWidget(context.WithoutCancel(ctx), wd.ID, func(w *pluginWidget) bool {
		if bytes.Equal(w.State, state) {
			return false
		}
		w.State = append(json.RawMessage(nil), state...)
		return true
	})
	if err != nil {
		log.Printf("plugin widget %s: saving its state: %v", wd.ID, err)
	}
}

// tileIndex tells whether an app with this URL or name is on the dashboard.
func (s *Server) tileIndex(ctx context.Context) func(url, name string) bool {
	tiles, _ := s.store.Tiles(ctx)
	have := map[string]bool{}
	for _, t := range tiles {
		have[strings.TrimRight(strings.ToLower(t.URL), "/")] = true
		have["name:"+strings.ToLower(t.Name)] = true
	}
	return func(url, name string) bool {
		return have[strings.TrimRight(strings.ToLower(url), "/")] || have["name:"+strings.ToLower(name)]
	}
}

// openSuggestions drops dismissed suggestions and those already on the dashboard.
func (s *Server) openSuggestions(ctx context.Context, wd pluginWidget, in []plugins.Suggestion) []plugins.Suggestion {
	if len(in) == 0 {
		return nil
	}
	onDash := s.tileIndex(ctx)
	var out []plugins.Suggestion
	for _, sg := range in {
		if !slices.Contains(wd.Dismissed, sg.Key) && !onDash(sg.URL, sg.Name) {
			out = append(out, sg)
		}
	}
	return out
}

// suggestion is one entry of GET /api/suggestions.
type suggestion struct {
	Source      string `json:"source"` // docker or plugin
	Name        string `json:"name"`
	URL         string `json:"url"`
	Icon        string `json:"icon"`
	Description string `json:"description"`
	Group       string `json:"group,omitempty"`
	// From: the Docker endpoint, or the widget's title
	From string `json:"from"`
	// Docker: the container; plugins: the widget and the suggestion key
	Container string `json:"container,omitempty"`
	Widget    string `json:"widget,omitempty"`
	Key       string `json:"key,omitempty"`
}

// handleSuggestions lists every suggested app: Docker's and the plugins'
// (from their latest results; a widget that has not run yet runs now).
func (s *Server) handleSuggestions(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	out := []suggestion{}
	onDash := s.tileIndex(ctx)
	if s.loadSettings(ctx).Widgets.Docker {
		for _, sg := range s.dockerSuggestions(ctx, onDash) {
			out = append(out, suggestion{Source: "docker", Name: sg.Name, URL: sg.URL, Icon: sg.Icon, Description: sg.Description,
				Group: sg.Group, From: sg.Endpoint, Container: sg.Container})
		}
	}
	ps := s.loadPlugins(ctx)
	for _, wd := range ps.Widgets {
		p := s.pluginPkg(ps, wd.Plugin)
		if !wd.Enabled || p == nil || p.Manifest == nil || p.Manifest.Code == nil {
			continue
		}
		res := s.plugEng.Get(plugins.WithRun(ctx, s.runOpts(ps, wd)), wd.ID, p.Manifest, wd.Settings)
		s.keepState(ctx, wd, res.State)
		from := wd.Title
		if from == "" {
			from = p.Manifest.Name
		}
		for _, sg := range s.openSuggestions(ctx, wd, res.Suggestions) {
			out = append(out, suggestion{Source: "plugin", Name: sg.Name, URL: sg.URL, Icon: sg.Icon, Description: sg.Description,
				From: from, Widget: wd.ID, Key: sg.Key})
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleSuggestionDismiss(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Key string `json:"key"`
	}
	if err := readJSON(r, &body); err != nil || body.Key == "" || len(body.Key) > 80 {
		httpErr(w, http.StatusBadRequest, "give the key of the suggestion")
		return
	}
	found, err := s.editWidget(r.Context(), r.PathValue("id"), func(wd *pluginWidget) bool {
		if slices.Contains(wd.Dismissed, body.Key) {
			return false
		}
		if len(wd.Dismissed) >= 500 { // forget the oldest
			wd.Dismissed = wd.Dismissed[1:]
		}
		wd.Dismissed = append(wd.Dismissed, body.Key)
		return true
	})
	s.answerEdit(w, found, err)
}

func (s *Server) handleSuggestionRestore(w http.ResponseWriter, r *http.Request) {
	found, err := s.editWidget(r.Context(), r.PathValue("id"), func(wd *pluginWidget) bool {
		wd.Dismissed = nil
		return true
	})
	s.answerEdit(w, found, err)
}

func (s *Server) answerEdit(w http.ResponseWriter, found bool, err error) {
	switch {
	case err != nil:
		httpErr(w, http.StatusInternalServerError, err.Error())
	case !found:
		httpErr(w, http.StatusNotFound, "no such widget")
	default:
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}
}
