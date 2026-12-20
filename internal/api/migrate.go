package api

import (
	"context"
	"fmt"
	"log"
	"time"
)

// migrate upgrades data saved by older versions. It runs at every start and
// after a backup is imported, so each step must be safe to repeat.
func (s *Server) migrate(ctx context.Context) error {
	// 0.19: the single admin password becomes the owner user
	var old authData
	if ok, _ := s.store.GetJSON(ctx, "auth", &old); ok {
		if err := s.store.MigrateOwner(ctx, old.Hash); err != nil {
			return fmt.Errorf("making the owner user: %w", err)
		}
	}
	// a fresh install: nothing saved yet and no admin password
	var none pluginState
	saved, err := s.store.GetJSON(ctx, "plugins", &none)
	if err != nil {
		return err
	}
	if !saved && s.starter && !s.authConfigured(ctx) {
		if err := s.addStarter(ctx); err != nil {
			log.Printf("starter widget not added: %v", err)
		}
	}
	// plugins installed from a URL that are now built in: loadPlugins
	// switches them over; save that and drop their downloaded code
	ps := s.loadPlugins(ctx)
	if err := s.savePlugins(ctx, ps); err != nil {
		return err
	}
	s.pruneCode(ps)
	if err := s.migrateBuiltinPulse(ctx); err != nil {
		return err
	}
	if err := s.migrateWidgetPrivacy(ctx); err != nil {
		return err
	}
	return s.migrateConnections(ctx)
}

// migrateWidgetPrivacy gives widgets their own "private" flag (CasaDash 0.7).
// Before, one switch decided whether visitors saw any widget; where it was
// off, every widget becomes private, so an update never shows visitors more.
// The switch itself now only covers the host stats widget.
func (s *Server) migrateWidgetPrivacy(ctx context.Context) error {
	ps := s.loadPlugins(ctx)
	if ps.PrivacySet {
		return nil
	}
	if !s.loadSettings(ctx).Widgets.Public {
		for i := range ps.Widgets {
			ps.Widgets[i].Private = true
		}
	}
	ps.PrivacySet = true
	return s.savePlugins(ctx, ps)
}

// migrateBuiltinPulse moves the old built-in Pulse widget (CasaDash 0.5 and
// older: settings.pulse) to a widget of the Pulse plugin, which is built in
// now. A grid tile that showed it shows the new widget instead.
func (s *Server) migrateBuiltinPulse(ctx context.Context) error {
	st := s.loadSettings(ctx)
	tiles, err := s.store.Tiles(ctx)
	if err != nil {
		return err
	}
	placed := false
	for _, t := range tiles {
		if t.Widget == "pulse" {
			placed = true
		}
	}
	if st.Pulse == nil && !st.Widgets.Pulse && !placed {
		return nil
	}
	ref := ""
	if st.Widgets.Pulse && st.Pulse != nil && st.Pulse.URL != "" {
		ps := s.loadPlugins(ctx)
		n := s.native("pulse")
		if n == nil {
			return fmt.Errorf("the Pulse plugin is missing")
		}
		m := n.Manifest
		if _, ok := ps.find("pulse"); !ok {
			ps.Installed = append(ps.Installed, installedPlugin{ID: "pulse", Source: sourceNative, InstalledAt: time.Now().UTC()})
		}
		clean, err := m.CleanSettings(map[string]any{"url": st.Pulse.URL, "token": st.Pulse.Token, "insecure": st.Pulse.Insecure})
		if err != nil {
			log.Printf("Pulse widget not moved to the plugin: %v", err)
		} else {
			wd := pluginWidget{ID: newWidgetID(), Plugin: m.ID, Title: "Pulse", Enabled: true, Settings: clean}
			// first, where the built-in widget used to be in the sidebar
			ps.Widgets = append([]pluginWidget{wd}, ps.Widgets...)
			if err := s.savePlugins(ctx, ps); err != nil {
				return err
			}
			ref = "plugin:" + wd.ID
			log.Printf("moved the built-in Pulse widget to the Pulse plugin (widget %s)", wd.ID)
		}
	}
	if ref != "" {
		err = s.store.RenameWidgetTiles(ctx, "pulse", ref)
	} else {
		err = s.store.DeleteWidgetTiles(ctx, "pulse")
	}
	if err != nil {
		return err
	}
	st.Pulse, st.Widgets.Pulse = nil, false
	return s.store.SetJSON(ctx, "settings", st)
}

// starterFeed is CasaDash's own release notes, shown on a fresh install so
// the dashboard isn't empty and shows how plugins work. It asks GitHub for
// the feed every 15 minutes; deleting the widget stops that.
const starterFeed = repoURL + "/releases.atom"

// addStarter installs the RSS plugin (the copy that ships with CasaDash, so
// no download) with one widget showing CasaDash's release notes.
func (s *Server) addStarter(ctx context.Context) error {
	l := s.legacyPkg("rss")
	if l == nil {
		return fmt.Errorf("the RSS plugin is missing")
	}
	clean, err := l.Manifest.CleanSettings(map[string]any{"url": starterFeed, "count": 5})
	if err != nil {
		return err
	}
	ps := pluginState{
		Installed:  []installedPlugin{{ID: "rss", Source: s.officialManifest("rss"), Manifest: l.Manifest, Readme: l.Readme, InstalledAt: time.Now().UTC()}},
		Widgets:    []pluginWidget{{ID: newWidgetID(), Plugin: "rss", Title: "CasaDash releases", Enabled: true, Settings: clean}},
		PrivacySet: true,
	}
	return s.savePlugins(ctx, ps)
}
