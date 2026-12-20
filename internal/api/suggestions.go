package api

// Suggested apps: links proposed as tiles, from Docker containers and from
// plugins (Output.suggestions). The admin adds one (it opens the tile
// editor) or dismisses it; dismissed plugin suggestions stay hidden until
// restored. Visitors never see suggestions.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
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
	return plugins.RunOpts{Widget: wd.ID, State: wd.State, LAN: ip.granted("lan"), Dismissed: wd.Dismissed}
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
	// widgets placed in groups are tiles without a name or link: leave
	// empty values out, or every app would look like it is on the dashboard
	for _, t := range tiles {
		if u := strings.TrimRight(strings.ToLower(strings.TrimSpace(t.URL)), "/"); u != "" {
			have[u] = true
		}
		if n := strings.ToLower(strings.TrimSpace(t.Name)); n != "" {
			have["name:"+n] = true
		}
	}
	return func(url, name string) bool {
		u := strings.TrimRight(strings.ToLower(strings.TrimSpace(url)), "/")
		n := strings.ToLower(strings.TrimSpace(name))
		return (u != "" && have[u]) || (n != "" && have["name:"+n])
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
	Source      string `json:"source"` // docker, plugin or network
	Name        string `json:"name"`
	URL         string `json:"url"`
	Icon        string `json:"icon"`
	Description string `json:"description"`
	Group       string `json:"group,omitempty"`
	// From: the Docker endpoint, or the widget's title
	From string `json:"from"`
	// Docker: the container; plugins: the widget. Key is for dismissing.
	Container string `json:"container,omitempty"`
	Widget    string `json:"widget,omitempty"`
	Key       string `json:"key"`
	// Docker: the image and compose stack; network: the server header
	Image string `json:"image,omitempty"`
	Stack string `json:"stack,omitempty"`
}

// dismissedState is stored under "suggestions": Docker and network-scan
// suggestions the admin dismissed (plugin ones are kept with their widget).
type dismissedState struct {
	Docker []string `json:"docker,omitempty"` // network ones start with "lan|"
}

func (s *Server) dismissedDocker(ctx context.Context) map[string]bool {
	var d dismissedState
	_, _ = s.store.GetJSON(ctx, "suggestions", &d)
	out := map[string]bool{}
	for _, k := range d.Docker {
		out[k] = true
	}
	return out
}

// handleSuggestions lists every suggested app: Docker's and the plugins'
// (from their latest results; a widget that has not run yet runs now).
func (s *Server) handleSuggestions(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	items, hidden := s.detectedApps(ctx)
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "dismissed": hidden})
}

// detectedApps lists the open suggestions and counts the dismissed ones.
func (s *Server) detectedApps(ctx context.Context) ([]suggestion, int) {
	out := []suggestion{}
	onDash := s.tileIndex(ctx)
	if s.loadSettings(ctx).Widgets.Docker {
		for _, sg := range s.dockerSuggestions(ctx, onDash) {
			out = append(out, suggestion{Source: "docker", Name: sg.Name, URL: sg.URL, Icon: sg.Icon, Description: sg.Description,
				Group: sg.Group, From: sg.Endpoint, Container: sg.Container, Key: sg.Key, Image: sg.Image, Stack: sg.Stack})
		}
	}
	out = append(out, s.networkSuggestions(ctx, onDash, out)...)
	ps := s.loadPlugins(ctx)
	hidden := len(s.dismissedDocker(ctx))
	for _, wd := range ps.Widgets {
		hidden += len(wd.Dismissed)
		p := s.pluginPkg(ps, wd.Plugin)
		// hidden widgets too: a plugin can be used only to find apps
		if p == nil || p.Manifest == nil || p.Manifest.Code == nil {
			continue
		}
		res := s.plugEng.Get(plugins.WithRun(ctx, s.runOpts(ps, wd)), wd.ID, p.Manifest, s.effective(ps, wd))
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
	return out, hidden
}

// pluginSuggests: some plugin widget's latest result, shown or hidden,
// offers apps to add (for the admin's Detected apps button).
func (s *Server) pluginSuggests(ctx context.Context, ps pluginState) bool {
	for _, wd := range ps.Widgets {
		if res := s.plugEng.Peek(wd.ID); res != nil && len(s.openSuggestions(ctx, wd, res.Suggestions)) > 0 {
			return true
		}
	}
	return false
}

// handleDismiss hides one suggestion: {"key"} for Docker, plus "widget"
// for a plugin's.
func (s *Server) handleDismiss(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Widget string `json:"widget"`
		Key    string `json:"key"`
	}
	if err := readJSON(r, &body); err != nil || body.Key == "" || len(body.Key) > 600 {
		httpErr(w, http.StatusBadRequest, "give the key of the suggestion")
		return
	}
	found, err := s.dismissSuggestion(r.Context(), body.Widget, body.Key)
	s.answerEdit(w, found, err)
}

// dismissSuggestion hides a suggestion: a plugin widget's when widget is
// set, else a Docker one. found is false for an unknown widget.
func (s *Server) dismissSuggestion(ctx context.Context, widget, key string) (bool, error) {
	if widget != "" {
		if len(key) > 80 {
			return true, errors.New("key too long")
		}
		found, err := s.editWidget(ctx, widget, func(wd *pluginWidget) bool {
			if slices.Contains(wd.Dismissed, key) {
				return false
			}
			if len(wd.Dismissed) >= 500 { // forget the oldest
				wd.Dismissed = wd.Dismissed[1:]
			}
			wd.Dismissed = append(wd.Dismissed, key)
			return true
		})
		s.plugEng.Forget(widget) // the plugin may hide it in the widget too
		return found, err
	}
	s.widgetMu.Lock()
	defer s.widgetMu.Unlock()
	var d dismissedState
	_, _ = s.store.GetJSON(ctx, "suggestions", &d)
	if !slices.Contains(d.Docker, key) {
		if len(d.Docker) >= 500 {
			d.Docker = d.Docker[1:]
		}
		d.Docker = append(d.Docker, key)
	}
	return true, s.store.SetJSON(ctx, "suggestions", d)
}

// handleRestoreAll brings back every dismissed suggestion.
func (s *Server) handleRestoreAll(w http.ResponseWriter, r *http.Request) {
	s.widgetMu.Lock()
	defer s.widgetMu.Unlock()
	ctx := r.Context()
	ps := s.loadPlugins(ctx)
	for i := range ps.Widgets {
		ps.Widgets[i].Dismissed = nil
	}
	err := s.savePlugins(ctx, ps)
	if err == nil {
		err = s.store.SetJSON(ctx, "suggestions", dismissedState{})
	}
	s.plugEng.Forget("")
	if err != nil {
		httpErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleSuggestionDismiss(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Key string `json:"key"`
	}
	if err := readJSON(r, &body); err != nil || body.Key == "" || len(body.Key) > 80 {
		httpErr(w, http.StatusBadRequest, "give the key of the suggestion")
		return
	}
	found, err := s.dismissSuggestion(r.Context(), r.PathValue("id"), body.Key)
	s.answerEdit(w, found, err)
}

func (s *Server) handleSuggestionRestore(w http.ResponseWriter, r *http.Request) {
	found, err := s.editWidget(r.Context(), r.PathValue("id"), func(wd *pluginWidget) bool {
		wd.Dismissed = nil
		return true
	})
	s.plugEng.Forget(r.PathValue("id"))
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
