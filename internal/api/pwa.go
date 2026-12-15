package api

// Installing CasaDash as an app (PWA) on a phone or desktop: the web app
// manifest. The icons, the offline page and the service worker are static
// files in web/public; the worker caches only the offline page and never
// touches the API (see web/public/sw.js).

import (
	"encoding/json"
	"net/http"
	"unicode/utf8"
)

func (s *Server) handleManifest(w http.ResponseWriter, r *http.Request) {
	st := s.loadSettings(r.Context())
	name := st.Title
	if name == "" {
		name = "CasaDash"
	}
	short := name
	if utf8.RuneCountInString(short) > 12 {
		short = string([]rune(short)[:12])
	}
	bg := "#0d1017"
	if st.Appearance.Theme == "light" {
		bg = "#eef1f6"
	}
	icon := func(src, size, purpose string) map[string]string {
		return map[string]string{"src": src, "sizes": size, "type": "image/png", "purpose": purpose}
	}
	m := map[string]any{
		"id":               "/",
		"name":             name,
		"short_name":       short,
		"description":      "Homelab dashboard",
		"start_url":        "/",
		"scope":            "/",
		"display":          "standalone",
		"background_color": bg,
		"theme_color":      bg,
		"icons": []map[string]string{
			icon("/icons/icon-192.png", "192x192", "any"),
			icon("/icons/icon-512.png", "512x512", "any"),
			icon("/icons/maskable-512.png", "512x512", "maskable"),
		},
	}
	w.Header().Set("Content-Type", "application/manifest+json")
	w.Header().Set("Cache-Control", "no-cache")
	_ = json.NewEncoder(w).Encode(m)
}
