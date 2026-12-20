package api

// Updating from the dashboard (installs made with install.sh): the admin
// confirms an update to the latest release on the About page; CasaDash
// writes a request that a root systemd unit picks up (internal/updater).
// Docker installs get the command to pull the new image instead.

import (
	"context"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/robogrikis/casadash/internal/store"
	"github.com/robogrikis/casadash/internal/updater"
)

// updateKind: "script" (install.sh with the update units), "docker", or
// "manual" (anything else: update the way you installed).
func (s *Server) updateKind() string {
	if s.inDocker() {
		return "docker"
	}
	if s.updaterDir != "" {
		if _, err := os.Stat(filepath.Join(s.updaterDir, updater.EnabledFile)); err == nil {
			return "script"
		}
	}
	return "manual"
}

func (s *Server) inDocker() bool {
	if os.Getenv("CASADASH_IN_DOCKER") == "1" {
		return true
	}
	for _, p := range []string{"/.dockerenv", "/run/.containerenv"} {
		if _, err := os.Stat(p); err == nil {
			return true
		}
	}
	return false
}

func (s *Server) updateStatus() *updater.Status {
	if s.updaterDir == "" {
		return nil
	}
	return updater.ReadStatus(s.updaterDir)
}

// updateRunning: asked for and not finished (a request older than 20
// minutes that nothing picked up doesn't block a new one).
func (s *Server) updateRunning() bool {
	if fi, err := os.Stat(filepath.Join(s.dataDir, updater.RequestFile)); err == nil && time.Since(fi.ModTime()) < 20*time.Minute {
		return true
	}
	st := s.updateStatus()
	return st != nil && st.State == "running" && time.Since(st.Started) < 20*time.Minute
}

func (s *Server) updateInfo() map[string]any {
	return map[string]any{"kind": s.updateKind(), "status": s.updateStatus(), "running": s.updateRunning()}
}

func (s *Server) handleUpdateStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.updateInfo())
}

// handleUpdate asks for an update to the latest release.
func (s *Server) handleUpdate(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Version string `json:"version"`
	}
	if err := readJSON(r, &body); err != nil {
		httpErr(w, http.StatusBadRequest, err.Error())
		return
	}
	switch s.updateKind() {
	case "docker":
		httpErr(w, http.StatusConflict, "this CasaDash runs in Docker: update it by pulling the new image")
		return
	case "manual":
		httpErr(w, http.StatusConflict, "updating from the dashboard needs an install made with install.sh (run it once more to set it up)")
		return
	}
	latest, _, _ := s.latestRelease(r.Context(), false)
	if latest == nil || body.Version != latest.Version || !newerVersion(latest.Version, s.version) {
		httpErr(w, http.StatusBadRequest, "only the latest release, when it is newer, can be installed from here")
		return
	}
	if s.updateRunning() {
		httpErr(w, http.StatusConflict, "an update is already running")
		return
	}
	if err := updater.WriteRequest(s.dataDir, body.Version); err != nil {
		httpErr(w, http.StatusConflict, err.Error())
		return
	}
	log.Printf("update: the admin asked for %s (now %s)", body.Version, s.version)
	writeJSON(w, http.StatusAccepted, s.updateInfo())
}

// noticeUpdate puts the result of the last update into the bell, once.
func (s *Server) noticeUpdate(ctx context.Context) {
	st := s.updateStatus()
	if st == nil || st.Finished.IsZero() || st.State == "running" {
		return
	}
	key := "update:" + st.Finished.UTC().Format(time.RFC3339Nano)
	n := store.Notification{Source: "update", Kind: "update", Link: "settings:about", Key: key}
	// a failed update is critical and stays open until the admin marks it done
	switch st.State {
	case "done":
		n.Severity, n.Title, n.Body = store.SevOK, "Updated to CasaDash "+st.To, "From "+st.From+". The database from before is kept in "+st.Backup+"."
	case "rolledback":
		n.Severity, n.State, n.Title, n.Body = store.SevCritical, store.StateOpen, "The update to "+st.To+" didn't work", st.Message
	default:
		n.Severity, n.State, n.Title, n.Body = store.SevCritical, store.StateOpen, "The update to "+st.To+" failed", st.Message
	}
	s.notify(ctx, n)
}
