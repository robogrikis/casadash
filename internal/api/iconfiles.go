package api

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Icons by name (jellyfin, mdi-floppy, si-github, sh-immich) are fetched by
// the CasaDash server once and kept in the data folder, so browsers, and
// visitors' browsers in particular, never contact the icon sites. Only the
// four icon sets below are fetched, at fixed addresses built from the name.
// Visitors can only load icons the dashboard uses; the admin can load any
// (the icon picker previews them).

const (
	maxIconSize  = 1 << 20
	iconMissTTL  = time.Hour
	dashIconsCDN = "https://cdn.jsdelivr.net/gh/homarr-labs/dashboard-icons"
)

var iconNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,90}$`)

// iconSource turns an icon name into the address it is fetched from and
// the file it is kept in. format picks png or svg for dashboard-icons.
func iconSource(name, format string) (src, file string, ok bool) {
	name = strings.ToLower(strings.TrimSpace(name))
	if !iconNameRe.MatchString(name) || strings.Contains(name, "..") {
		return "", "", false
	}
	switch {
	case strings.HasPrefix(name, "mdi-"):
		return "https://api.iconify.design/mdi/" + name[4:] + ".svg?color=%23ffffff", name + ".svg", true
	case strings.HasPrefix(name, "si-"):
		return "https://api.iconify.design/simple-icons/" + name[3:] + ".svg?color=%23ffffff", name + ".svg", true
	case strings.HasPrefix(name, "sh-"):
		return "https://cdn.jsdelivr.net/gh/selfhst/icons/png/" + name[3:] + ".png", name + ".png", true
	}
	for _, ext := range []string{".png", ".svg", ".webp"} {
		name = strings.TrimSuffix(name, ext)
	}
	if format != "svg" {
		format = "png"
	}
	return dashIconsCDN + "/" + format + "/" + name + "." + format, name + "." + format, true
}

type iconFiles struct {
	mu     sync.Mutex
	misses map[string]time.Time // icons the icon site doesn't have
	fetch  sync.Mutex           // one download at a time
}

// iconsInUse lists the icon names the dashboard shows: apps, plugin
// widgets, the projects in Releases widgets and the logo.
func (s *Server) iconsInUse(ctx context.Context) map[string]bool {
	in := map[string]bool{}
	add := func(n string) {
		if n = strings.ToLower(strings.TrimSpace(n)); n != "" {
			in[n] = true
		}
	}
	add(s.loadSettings(ctx).Appearance.Logo)
	if tiles, err := s.store.Tiles(ctx); err == nil {
		for _, t := range tiles {
			add(t.Icon)
		}
	}
	ps := s.loadPlugins(ctx)
	for _, wd := range ps.Widgets {
		if m := s.manifestFor(ps, wd.Plugin); m != nil {
			add(m.Icon)
		}
		if wd.Plugin == releasesID && wd.Enabled { // each project's icon
			for _, p := range widgetProjects(wd) {
				add(p.IconName())
			}
		}
	}
	return in
}

func (s *Server) handleIconFile(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	src, file, ok := iconSource(name, r.URL.Query().Get("f"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	dir := filepath.Join(s.dataDir, "icons")
	path := filepath.Join(dir, file)
	if _, err := os.Stat(path); err != nil {
		if !s.isAuthed(r) && !s.iconsInUse(r.Context())[strings.ToLower(strings.TrimSpace(name))] {
			http.NotFound(w, r)
			return
		}
		if err := s.fetchIcon(r.Context(), src, dir, file); err != nil {
			code := http.StatusBadGateway
			if errors.Is(err, errNoIcon) {
				code = http.StatusNotFound
			}
			http.Error(w, err.Error(), code)
			return
		}
	}
	h := w.Header()
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "public, max-age=604800")
	if strings.HasSuffix(file, ".svg") {
		h.Set("Content-Type", "image/svg+xml")
	}
	http.ServeFile(w, r, path)
}

var errNoIcon = errors.New("no such icon")

// fetchIcon downloads one icon into dir/file.
func (s *Server) fetchIcon(ctx context.Context, src, dir, file string) error {
	c := &s.iconFiles
	c.mu.Lock()
	if t, ok := c.misses[file]; ok && time.Since(t) < iconMissTTL {
		c.mu.Unlock()
		return errNoIcon
	}
	c.mu.Unlock()

	c.fetch.Lock()
	defer c.fetch.Unlock()
	path := filepath.Join(dir, file)
	if _, err := os.Stat(path); err == nil {
		return nil // fetched while we waited
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, src, nil)
	req.Header.Set("User-Agent", "CasaDash")
	resp, err := s.iconClient.Do(req)
	if err != nil {
		return fmt.Errorf("icon: %w", unwrapErr(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		c.mu.Lock()
		if c.misses == nil {
			c.misses = map[string]time.Time{}
		}
		c.misses[file] = time.Now()
		c.mu.Unlock()
		return errNoIcon
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("icon: %s", resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxIconSize+1))
	if err != nil {
		return fmt.Errorf("icon: %w", err)
	}
	if len(data) > maxIconSize || !iconLooksRight(file, data) {
		return errors.New("icon: unexpected file")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// iconLooksRight checks the downloaded bytes match the file type.
func iconLooksRight(file string, data []byte) bool {
	switch filepath.Ext(file) {
	case ".svg":
		head := data[:min(len(data), 1024)]
		return bytes.Contains(head, []byte("<svg"))
	case ".png":
		return bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n"))
	}
	return false
}
