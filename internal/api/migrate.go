package api

import (
	"context"
	"fmt"
	"log"
)

// migrate upgrades data saved by older versions. It runs at every start and
// after a backup is imported, so each step must be safe to repeat.
func (s *Server) migrate(ctx context.Context) error {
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
	return s.migrateWidgetPrivacy(ctx)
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
		m := s.manifestFor(ps, "pulse")
		if m == nil {
			return fmt.Errorf("the Pulse plugin is missing")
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
