package api

// Themes as files: the look of the dashboard (theme, accent, wallpaper,
// blur, dim, tile size, descriptions and the tile style, i.e. custom CSS
// for every tile) exported as a small JSON file and applied from one.
// Applying is an ordinary appearance change: in the history, undoable.
// Everything in a theme file is checked like the same setting typed in:
// the tile style through cleanTileCSS, the wallpaper like MCP's (colours,
// colour-only gradients or an image address; a file from this dashboard's
// media library isn't exported, since it wouldn't exist elsewhere).

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

// themeFile is the file format ("casadashTheme": 1).
type themeFile struct {
	Format      int       `json:"casadashTheme"`
	Name        string    `json:"name"`
	Description string    `json:"description,omitempty"`
	Look        themeLook `json:"appearance"`
}

type themeLook struct {
	Theme        *string `json:"theme,omitempty"`
	Accent       *string `json:"accent,omitempty"`
	Wallpaper    *string `json:"wallpaper,omitempty"`
	Fallback     *string `json:"fallback,omitempty"`
	Blur         *int    `json:"blur,omitempty"`
	Dim          *int    `json:"dim,omitempty"`
	TileSize     *string `json:"tileSize,omitempty"`
	Descriptions *bool   `json:"descriptions,omitempty"`
	TileCSS      *string `json:"tileCss,omitempty"`
}

func portable(v string) bool { return v != "" && !strings.HasPrefix(v, "/uploads/") }

func (s *Server) handleThemeExport(w http.ResponseWriter, r *http.Request) {
	st := s.loadSettings(r.Context())
	ap := st.Appearance
	name := clip(r.URL.Query().Get("name"), 60)
	if name == "" {
		name = st.Title + " theme"
	}
	tf := themeFile{Format: 1, Name: name, Look: themeLook{
		Theme: &ap.Theme, Accent: &ap.Accent, Blur: &ap.Blur, Dim: &ap.Dim,
		TileSize: &ap.TileSize, Descriptions: &ap.Descriptions, TileCSS: &ap.TileCSS,
	}}
	if portable(ap.Wallpaper) {
		tf.Look.Wallpaper = &ap.Wallpaper
	}
	if portable(ap.Fallback) {
		tf.Look.Fallback = &ap.Fallback
	}
	w.Header().Set("Content-Disposition", `attachment; filename="casadash-theme.json"`)
	writeJSON(w, http.StatusOK, tf)
}

// readTheme checks a theme file; it returns what it would change, in words.
func (s *Server) readTheme(tf themeFile) ([]string, error) {
	if tf.Format != 1 {
		return nil, errors.New("this isn't a CasaDash theme file (casadashTheme: 1)")
	}
	l := tf.Look
	var ch []string
	if l.Theme != nil {
		if *l.Theme != "dark" && *l.Theme != "light" {
			return nil, errors.New("theme is dark or light")
		}
		ch = append(ch, *l.Theme+" theme")
	}
	if l.Accent != nil {
		if !hexColor.MatchString(strings.ToLower(*l.Accent)) {
			return nil, errors.New("accent must be a colour like #4f8cff")
		}
		ch = append(ch, "accent "+strings.ToLower(*l.Accent))
	}
	for _, f := range []struct {
		what string
		v    *string
	}{{"wallpaper", l.Wallpaper}, {"video fallback", l.Fallback}} {
		if f.v == nil {
			continue
		}
		if strings.HasPrefix(*f.v, "/uploads/") {
			return nil, fmt.Errorf("the %s is a file from another dashboard's media library", f.what)
		}
		if err := s.checkBackground(*f.v); err != nil {
			return nil, fmt.Errorf("%s: %w", f.what, err)
		}
		if f.what == "video fallback" && videoExt(*f.v) {
			return nil, errors.New("the video fallback can't be a video")
		}
		ch = append(ch, f.what)
	}
	for _, f := range []struct {
		what   string
		v      *int
		lo, hi int
	}{{"blur", l.Blur, 0, 40}, {"dim", l.Dim, 0, 90}} {
		if f.v != nil {
			if *f.v < f.lo || *f.v > f.hi {
				return nil, fmt.Errorf("%s is %d to %d", f.what, f.lo, f.hi)
			}
			ch = append(ch, f.what)
		}
	}
	if l.TileSize != nil {
		if *l.TileSize != "s" && *l.TileSize != "m" && *l.TileSize != "l" {
			return nil, errors.New("tileSize is s, m or l")
		}
		ch = append(ch, "tile size")
	}
	if l.Descriptions != nil {
		ch = append(ch, "descriptions")
	}
	if l.TileCSS != nil {
		if _, err := cleanTileCSS(*l.TileCSS); err != nil {
			return nil, fmt.Errorf("tile style: %w", err)
		}
		ch = append(ch, "tile style")
	}
	if len(ch) == 0 {
		return nil, errors.New("the theme file changes nothing")
	}
	return ch, nil
}

// handleThemeApply applies a theme file to the dashboard's appearance (the
// default for every page). With "wallpaper": false its wallpaper is left out.
func (s *Server) handleThemeApply(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Theme     themeFile `json:"theme"`
		Wallpaper *bool     `json:"wallpaper"`
	}
	if err := readJSON(r, &body); err != nil {
		httpErr(w, http.StatusBadRequest, "not a theme file: "+err.Error())
		return
	}
	if body.Wallpaper != nil && !*body.Wallpaper {
		body.Theme.Look.Wallpaper, body.Theme.Look.Fallback = nil, nil
	}
	if _, err := s.readTheme(body.Theme); err != nil {
		httpErr(w, http.StatusBadRequest, err.Error())
		return
	}
	prev := s.loadSettings(r.Context())
	st := prev
	ap, l := &st.Appearance, body.Theme.Look
	set := func(dst *string, v *string) {
		if v != nil {
			*dst = *v
		}
	}
	set(&ap.Theme, l.Theme)
	set(&ap.Accent, l.Accent)
	ap.Accent = strings.ToLower(ap.Accent)
	set(&ap.Wallpaper, l.Wallpaper)
	set(&ap.Fallback, l.Fallback)
	set(&ap.TileSize, l.TileSize)
	if l.Blur != nil {
		ap.Blur = *l.Blur
	}
	if l.Dim != nil {
		ap.Dim = *l.Dim
	}
	if l.Descriptions != nil {
		ap.Descriptions = *l.Descriptions
	}
	if l.TileCSS != nil {
		ap.TileCSS, _ = cleanTileCSS(*l.TileCSS)
	}
	st.normalize(prev)
	if err := s.store.SetJSON(r.Context(), "settings", st); err != nil {
		httpErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, st.admin())
}

// handleThemeCheck reads a theme file without applying it: what it changes
// and which other sites its wallpaper would load from, for the admin to confirm.
func (s *Server) handleThemeCheck(w http.ResponseWriter, r *http.Request) {
	var tf themeFile
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&tf); err != nil {
		httpErr(w, http.StatusBadRequest, "not a theme file: "+err.Error())
		return
	}
	ch, err := s.readTheme(tf)
	if err != nil {
		httpErr(w, http.StatusBadRequest, err.Error())
		return
	}
	var hosts []string
	for _, v := range []*string{tf.Look.Wallpaper, tf.Look.Fallback} {
		if v != nil && (strings.HasPrefix(*v, "http://") || strings.HasPrefix(*v, "https://")) {
			h := strings.SplitN(strings.SplitN(*v, "://", 2)[1], "/", 2)[0]
			hosts = append(hosts, h)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"name": clip(tf.Name, 60), "description": clip(tf.Description, 300), "changes": ch, "imageHosts": hosts})
}
