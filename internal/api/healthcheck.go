package api

import (
	"github.com/robogrikis/casadash/internal/health"
	"github.com/robogrikis/casadash/internal/store"
)

// HealthTargets: what the health check pings, one address per app with the
// check switched on: its own health check address if it has one, else its
// link. Widgets and apps without an address are left out.
func HealthTargets(tiles []store.Tile) []health.Target {
	var out []health.Target
	for _, t := range tiles {
		if !t.Ping || t.Widget != "" {
			continue
		}
		u := t.StatusURL
		if u == "" {
			u = t.URL
		}
		if u != "" {
			out = append(out, health.Target{ID: t.ID, URL: u})
		}
	}
	return out
}
