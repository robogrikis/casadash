package api

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/robogrikis/casadash/internal/media"
)

// The media library: files uploaded to CasaDash (wallpapers, logos, tile
// icons), where each one is used, and deleting the ones you don't need.
// Only this one uploads folder is shown; CasaDash never browses the disk.

var uploadName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,80}\.(png|jpg|jpeg|webp|gif|svg|avif|mp4|webm|mov)$`)

type uploadFile struct {
	Name     string      `json:"name"`
	URL      string      `json:"url"`
	Kind     string      `json:"kind"` // image | video
	Size     int64       `json:"size"`
	Modified time.Time   `json:"modified"`
	UsedBy   []string    `json:"usedBy"` // e.g. "Wallpaper", "App: Jellyfin"
	Video    *media.Info `json:"video,omitempty"`
}

// uploadUses lists where each /uploads/ file is used.
func (s *Server) uploadUses(ctx context.Context) map[string][]string {
	uses := map[string][]string{}
	add := func(ref, what string) {
		if name, ok := strings.CutPrefix(strings.TrimSpace(ref), "/uploads/"); ok {
			uses[name] = append(uses[name], what)
		}
	}
	st := s.loadSettings(ctx)
	add(st.Appearance.Wallpaper, "Wallpaper")
	add(st.Appearance.Fallback, "Wallpaper when video is off")
	add(st.Appearance.Logo, "Logo")
	if pages, err := s.store.Pages(ctx); err == nil {
		for _, p := range pages {
			l := lookOf(p)
			if l.Wallpaper != nil {
				add(*l.Wallpaper, "Wallpaper of page "+p.Name)
			}
			if l.Fallback != nil {
				add(*l.Fallback, "Wallpaper of page "+p.Name+" when video is off")
			}
		}
	}
	if tiles, err := s.store.Tiles(ctx); err == nil {
		for _, t := range tiles {
			name := t.Name
			if name == "" {
				name = "a widget"
			}
			add(t.Icon, "App: "+name)
		}
	}
	if users, err := s.store.Users(ctx); err == nil {
		for _, u := range users {
			add(u.Avatar, "Picture of "+u.Name)
		}
	}
	for _, wd := range s.loadPlugins(ctx).Widgets {
		if wd.Plugin != linksID {
			continue
		}
		name := wd.Title
		if name == "" {
			name = "Links"
		}
		links, _ := wd.Settings["links"].([]any)
		for _, l := range links {
			if m, ok := l.(map[string]any); ok {
				icon, _ := m["icon"].(string)
				add(icon, "Links widget: "+name)
			}
		}
	}
	return uses
}

func (s *Server) handleUploadList(w http.ResponseWriter, r *http.Request) {
	out, err := s.uploadList(r.Context())
	if err != nil {
		httpErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// uploadList lists the media library, newest first.
func (s *Server) uploadList(ctx context.Context) ([]uploadFile, error) {
	entries, err := os.ReadDir(s.uploadDir)
	if err != nil {
		return nil, fmt.Errorf("reading the media library: %w", err)
	}
	uses := s.uploadUses(ctx)
	out := []uploadFile{}
	for _, e := range entries {
		if e.IsDir() || !uploadName.MatchString(e.Name()) {
			continue
		}
		fi, err := e.Info()
		if err != nil {
			continue
		}
		f := uploadFile{Name: e.Name(), URL: "/uploads/" + e.Name(), Kind: "image", Size: fi.Size(), Modified: fi.ModTime().UTC(), UsedBy: uses[e.Name()]}
		if f.UsedBy == nil {
			f.UsedBy = []string{}
		}
		if videoExt(e.Name()) {
			f.Kind = "video"
			if info, err := media.Probe(filepath.Join(s.uploadDir, e.Name())); err == nil {
				f.Video = &info
			}
		}
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Modified.After(out[j].Modified) })
	return out, nil
}

// uploadPath checks a file name from the URL and returns its path.
func (s *Server) uploadPath(w http.ResponseWriter, r *http.Request) (string, string, bool) {
	name := r.PathValue("name")
	if !uploadName.MatchString(name) {
		httpErr(w, http.StatusBadRequest, "bad file name")
		return "", "", false
	}
	p := filepath.Join(s.uploadDir, name)
	if _, err := os.Stat(p); err != nil {
		httpErr(w, http.StatusNotFound, "no such file")
		return "", "", false
	}
	return name, p, true
}

// handleUploadDelete deletes a file that nothing uses any more.
func (s *Server) handleUploadDelete(w http.ResponseWriter, r *http.Request) {
	name, p, ok := s.uploadPath(w, r)
	if !ok {
		return
	}
	if used := s.uploadUses(r.Context())[name]; len(used) > 0 {
		httpErr(w, http.StatusConflict, "Still in use ("+strings.Join(used, ", ")+"). Choose something else there first.")
		return
	}
	if err := os.Remove(p); err != nil {
		httpErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handleUploadMute removes the sound track from a video uploaded before
// CasaDash did that on upload. Browsers keep uploads cached for long, so the
// result gets a new name, and the wallpaper settings that used the old file
// move to it.
func (s *Server) handleUploadMute(w http.ResponseWriter, r *http.Request) {
	name, p, ok := s.uploadPath(w, r)
	if !ok {
		return
	}
	newName := randomName() + filepath.Ext(name)
	np := filepath.Join(s.uploadDir, newName)
	changed, err := media.StripAudio(p, np)
	if err != nil {
		httpErr(w, http.StatusBadRequest, "couldn't remove the sound: "+err.Error())
		return
	}
	if !changed {
		writeJSON(w, http.StatusOK, map[string]any{"changed": false, "url": "/uploads/" + name})
		return
	}
	ctx := r.Context()
	st := s.loadSettings(ctx)
	if st.Appearance.Wallpaper == "/uploads/"+name {
		st.Appearance.Wallpaper = "/uploads/" + newName
		if err := s.store.SetJSON(ctx, "settings", st); err != nil {
			os.Remove(np)
			httpErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	// pages with this video as their own wallpaper
	if pages, err := s.store.Pages(ctx); err == nil {
		for _, pg := range pages {
			if l := lookOf(pg); l.Wallpaper != nil && *l.Wallpaper == "/uploads/"+name {
				*l.Wallpaper = "/uploads/" + newName
				pg.Look = l.raw()
				_ = s.store.UpdatePage(ctx, pg)
			}
		}
	}
	if len(s.uploadUses(ctx)[name]) == 0 {
		_ = os.Remove(p)
	}
	writeJSON(w, http.StatusOK, map[string]any{"changed": true, "url": "/uploads/" + newName})
}

// muteVideo removes the sound tracks of an uploaded MP4/MOV in place, so
// the file name (and every place it is used) stays the same.
func (s *Server) muteVideo(name string) bool {
	p := filepath.Join(s.uploadDir, name)
	tmp := p + ".tmp"
	changed, err := media.StripAudio(p, tmp)
	if err != nil {
		log.Printf("removing sound from %s: %v", name, err)
		return false
	}
	if !changed {
		return false
	}
	if err := os.Rename(tmp, p); err != nil {
		os.Remove(tmp)
		log.Printf("removing sound from %s: %v", name, err)
		return false
	}
	return true
}
