// Package updater replaces the CasaDash binary with a newer official
// release when the dashboard asks for it (installs made with install.sh).
//
// The dashboard runs sandboxed as its own user and can't replace its own
// binary, so it only writes a request file into its data folder. A systemd
// path unit notices it and starts casadash-update.service, which runs
// `casadash update-run` as root. That run:
//
//   - reads and deletes the request; accepts only a version newer than the
//     installed one (so a compromised dashboard can't ask for a downgrade);
//   - downloads that release's binary and SHA256SUMS from the official
//     GitHub release and checks the binary against them;
//   - stops CasaDash, backs up the database, keeps the old binary;
//   - installs the new binary, starts CasaDash and waits until it answers;
//   - if it doesn't, puts the old binary and database back and starts that.
//
// Progress goes to a status file in a root-owned folder that the dashboard
// can read but not write.
package updater

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// RequestFile is the name of the request in the dashboard's data folder.
const RequestFile = "update-request"

// StatusFile is the name of the status in the updater's folder.
const StatusFile = "status.json"

// EnabledFile marks an install that has the update units (install.sh).
const EnabledFile = "enabled"

var versionRe = regexp.MustCompile(`^v\d{1,4}\.\d{1,4}\.\d{1,4}$`)

// Request is what the dashboard writes.
type Request struct {
	Version string    `json:"version"`
	At      time.Time `json:"at"`
}

// Status is what the updater writes, step by step.
type Status struct {
	// State: running, done, failed (nothing changed or put back), rolledback
	State    string    `json:"state"`
	From     string    `json:"from"`
	To       string    `json:"to"`
	Step     string    `json:"step"`
	Message  string    `json:"message,omitempty"`
	Started  time.Time `json:"started"`
	Finished time.Time `json:"finished,omitzero"`
	Backup   string    `json:"backup,omitempty"`
}

// Config says where things are. The zero values are filled by Defaults.
type Config struct {
	DataDir  string // the dashboard's data folder (/var/lib/casadash)
	StateDir string // root-owned: status and backups (/var/lib/casadash-update)
	Bin      string // the binary (/usr/local/bin/casadash)
	Service  string // casadash.service
	Arch     string // amd64, arm64
	// Releases is where release files are downloaded from:
	// <Releases>/<version>/<file>.
	Releases string
	// HealthURL is asked after the restart: 200 means CasaDash is up.
	HealthURL string
	Client    *http.Client
	// Systemctl runs systemctl (tests replace it).
	Systemctl func(ctx context.Context, args ...string) error
	// Version reports a binary's version (tests replace it).
	Version func(ctx context.Context, bin string) (string, error)
	// Wait: how long a restarted CasaDash has to answer, and how often to ask.
	Wait, Poll time.Duration
	Now        func() time.Time
}

// Defaults fills what's not set, for a normal install.
func (c *Config) Defaults() {
	if c.DataDir == "" {
		c.DataDir = "/var/lib/casadash"
	}
	if c.StateDir == "" {
		c.StateDir = "/var/lib/casadash-update"
	}
	if c.Bin == "" {
		c.Bin = "/usr/local/bin/casadash"
	}
	if c.Service == "" {
		c.Service = "casadash.service"
	}
	if c.Releases == "" {
		c.Releases = "https://github.com/robogrikis/casadash/releases/download"
	}
	if c.Client == nil {
		c.Client = &http.Client{Timeout: 10 * time.Minute}
	}
	if c.Systemctl == nil {
		c.Systemctl = func(ctx context.Context, args ...string) error {
			out, err := exec.CommandContext(ctx, "systemctl", args...).CombinedOutput()
			if err != nil {
				return fmt.Errorf("systemctl %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
			}
			return nil
		}
	}
	if c.Version == nil {
		c.Version = func(ctx context.Context, bin string) (string, error) {
			out, err := exec.CommandContext(ctx, bin, "-version").Output()
			return strings.TrimSpace(string(out)), err
		}
	}
	if c.Wait == 0 {
		c.Wait = 60 * time.Second
	}
	if c.Poll == 0 {
		c.Poll = time.Second
	}
	if c.Now == nil {
		c.Now = time.Now
	}
}

// HealthURLFor turns a listen address (":3000", "0.0.0.0:3000") into the
// local address to ask.
func HealthURLFor(addr string) string {
	port := "3000"
	if i := strings.LastIndex(addr, ":"); i >= 0 && i+1 < len(addr) {
		port = addr[i+1:]
	}
	if _, err := strconv.Atoi(port); err != nil {
		port = "3000"
	}
	return "http://127.0.0.1:" + port + "/api/health"
}

// ReadStatus reads the status for the dashboard (nil when there is none).
func ReadStatus(stateDir string) *Status {
	b, err := os.ReadFile(filepath.Join(stateDir, StatusFile))
	if err != nil {
		return nil
	}
	var st Status
	if json.Unmarshal(b, &st) != nil {
		return nil
	}
	return &st
}

// WriteRequest is called by the dashboard. It fails if a request is
// already waiting.
func WriteRequest(dataDir, version string) error {
	if !versionRe.MatchString(version) {
		return fmt.Errorf("not a version: %q", version)
	}
	b, _ := json.Marshal(Request{Version: version, At: time.Now().UTC()})
	f, err := os.OpenFile(filepath.Join(dataDir, RequestFile), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o640)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return errors.New("an update was already asked for and hasn't started yet")
		}
		return err
	}
	if _, err := f.Write(b); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// Run does one update, if one was asked for. Errors are also in the status.
func Run(ctx context.Context, c Config) error {
	c.Defaults()
	if err := os.MkdirAll(c.StateDir, 0o755); err != nil {
		return err
	}
	req, err := takeRequest(c.DataDir)
	if err != nil {
		return err
	}
	if req == nil {
		log.Print("update: nothing asked for")
		return nil
	}
	u := &run{c: c, st: Status{State: "running", To: req.Version, Started: c.Now().UTC(), Step: "Starting"}}
	err = u.do(ctx)
	if err != nil && u.st.State == "running" {
		u.st.State = "failed"
	}
	if err != nil {
		u.st.Message = err.Error()
		log.Printf("update to %s: %v", req.Version, err)
	}
	u.st.Finished = c.Now().UTC()
	u.save()
	return err
}

// takeRequest reads and removes the request, without following links
// (the folder belongs to the dashboard's user).
func takeRequest(dataDir string) (*Request, error) {
	p := filepath.Join(dataDir, RequestFile)
	f, err := os.OpenFile(p, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		_ = os.Remove(p)
		return nil, fmt.Errorf("reading the request: %w", err)
	}
	defer f.Close()
	defer os.Remove(p)
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() {
		return nil, errors.New("the request is not a plain file")
	}
	b, err := io.ReadAll(io.LimitReader(f, 4096))
	if err != nil {
		return nil, err
	}
	var r Request
	if err := json.Unmarshal(b, &r); err != nil || !versionRe.MatchString(r.Version) {
		return nil, errors.New("the request doesn't name a version")
	}
	return &r, nil
}

type run struct {
	c  Config
	st Status
}

func (u *run) step(s string) {
	u.st.Step = s
	log.Printf("update to %s: %s", u.st.To, s)
	u.save()
}

// save writes the status atomically into the root-owned folder.
func (u *run) save() {
	b, _ := json.MarshalIndent(u.st, "", "  ")
	tmp := filepath.Join(u.c.StateDir, StatusFile+".tmp")
	if err := os.WriteFile(tmp, b, 0o644); err == nil {
		_ = os.Rename(tmp, filepath.Join(u.c.StateDir, StatusFile))
	}
}

func (u *run) do(ctx context.Context) error {
	c := u.c
	cur, err := c.Version(ctx, c.Bin)
	if err != nil {
		return fmt.Errorf("can't tell the installed version: %w", err)
	}
	u.st.From = cur
	if !Newer(u.st.To, cur) {
		return fmt.Errorf("%s is not newer than the installed %s; nothing changed", u.st.To, cur)
	}

	// download and check
	u.step("Downloading " + u.st.To)
	work := filepath.Join(c.StateDir, "download")
	_ = os.RemoveAll(work)
	if err := os.MkdirAll(work, 0o700); err != nil {
		return err
	}
	defer os.RemoveAll(work)
	name := "casadash-linux-" + c.Arch
	newBin := filepath.Join(work, name)
	if err := u.download(ctx, name, newBin, 300<<20); err != nil {
		return err
	}
	sums := filepath.Join(work, "SHA256SUMS")
	if err := u.download(ctx, "SHA256SUMS", sums, 1<<20); err != nil {
		return err
	}
	u.step("Checking the download")
	if err := checkSum(newBin, sums, name); err != nil {
		return err
	}
	if err := os.Chmod(newBin, 0o755); err != nil {
		return err
	}
	if v, err := c.Version(ctx, newBin); err != nil || v != u.st.To {
		return fmt.Errorf("the downloaded file doesn't run as CasaDash %s (got %q, %v); nothing changed", u.st.To, v, err)
	}

	// stop, back up, replace
	u.step("Stopping CasaDash")
	if err := c.Systemctl(ctx, "stop", c.Service); err != nil {
		return fmt.Errorf("%w; nothing changed", err)
	}
	u.step("Backing up the database")
	backup := filepath.Join(c.StateDir, "backups", fmt.Sprintf("%s-%s", cur, c.Now().UTC().Format("20060102-150405")))
	if err := backupData(c.DataDir, backup); err != nil {
		_ = c.Systemctl(ctx, "start", c.Service)
		return fmt.Errorf("backing up the database: %w; nothing changed", err)
	}
	u.st.Backup = backup
	pruneBackups(filepath.Join(c.StateDir, "backups"), 3)
	old := c.Bin + ".old"
	if err := copyFile(c.Bin, old, 0o755); err != nil {
		_ = c.Systemctl(ctx, "start", c.Service)
		return fmt.Errorf("keeping the old version: %w; nothing changed", err)
	}
	u.step("Installing " + u.st.To)
	if err := installFile(newBin, c.Bin); err != nil {
		_ = c.Systemctl(ctx, "start", c.Service)
		return fmt.Errorf("installing: %w; nothing changed", err)
	}

	// start and check; roll back if it doesn't come up
	u.step("Starting CasaDash " + u.st.To)
	err = c.Systemctl(ctx, "start", c.Service)
	if err == nil {
		err = u.healthy(ctx)
	}
	if err == nil {
		u.st.State, u.st.Step = "done", "Updated to "+u.st.To
		return nil
	}
	u.step("Putting " + cur + " back")
	u.st.State = "rolledback"
	why := err
	_ = c.Systemctl(ctx, "stop", c.Service)
	if err := installFile(old, c.Bin); err != nil {
		u.st.State = "failed"
		return fmt.Errorf("%s didn't start (%v), and putting %s back failed: %v. The old binary is at %s, the database backup in %s", u.st.To, why, cur, err, old, backup)
	}
	if err := restoreData(backup, c.DataDir); err != nil {
		u.st.State = "failed"
		return fmt.Errorf("%s didn't start (%v), and restoring the database failed: %v. The backup is in %s", u.st.To, why, err, backup)
	}
	err = c.Systemctl(ctx, "start", c.Service)
	if err == nil {
		err = u.healthy(ctx)
	}
	if err != nil {
		u.st.State = "failed"
		return fmt.Errorf("%s didn't start (%v), %s is back but didn't start either: %v. See journalctl -u casadash", u.st.To, why, cur, err)
	}
	return fmt.Errorf("%s didn't start (%v); %s and its database are back", u.st.To, why, cur)
}

func (u *run) download(ctx context.Context, name, to string, limit int64) error {
	url := u.c.Releases + "/" + u.st.To + "/" + name
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	req.Header.Set("User-Agent", "CasaDash-updater")
	resp, err := u.c.Client.Do(req)
	if err != nil {
		return fmt.Errorf("downloading %s: %w; nothing changed", name, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("downloading %s: %s; nothing changed", name, resp.Status)
	}
	f, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	n, err := io.Copy(f, io.LimitReader(resp.Body, limit+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("downloading %s: %w; nothing changed", name, err)
	}
	if n > limit {
		return fmt.Errorf("%s is too big; nothing changed", name)
	}
	return nil
}

func (u *run) healthy(ctx context.Context) error {
	deadline := u.c.Now().Add(u.c.Wait)
	var last error
	for {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u.c.HealthURL, nil)
		cl := &http.Client{Timeout: 5 * time.Second, Transport: u.c.Client.Transport}
		resp, err := cl.Do(req)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
			err = fmt.Errorf("answered %s", resp.Status)
		}
		last = err
		if !u.c.Now().Before(deadline) {
			return fmt.Errorf("no answer within %s: %v", u.c.Wait, last)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(u.c.Poll):
		}
	}
}

func checkSum(file, sums, name string) error {
	f, err := os.Open(sums)
	if err != nil {
		return err
	}
	defer f.Close()
	want := ""
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) == 2 && strings.TrimPrefix(fields[1], "*") == name {
			want = strings.ToLower(fields[0])
		}
	}
	if want == "" {
		return fmt.Errorf("SHA256SUMS has no line for %s; nothing changed", name)
	}
	b, err := os.Open(file)
	if err != nil {
		return err
	}
	defer b.Close()
	h := sha256.New()
	if _, err := io.Copy(h, b); err != nil {
		return err
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != want {
		return fmt.Errorf("checksum mismatch for %s; nothing changed", name)
	}
	return nil
}

// dbFiles are the database and SQLite's side files.
var dbFiles = []string{"casadash.db", "casadash.db-wal", "casadash.db-shm"}

func backupData(dataDir, to string) error {
	if err := os.MkdirAll(to, 0o700); err != nil {
		return err
	}
	for _, n := range dbFiles {
		src := filepath.Join(dataDir, n)
		if fi, err := os.Lstat(src); err != nil || !fi.Mode().IsRegular() {
			continue // not there (or not a plain file: never follow links as root)
		}
		if err := copyFile(src, filepath.Join(to, n), 0o600); err != nil {
			return err
		}
	}
	if _, err := os.Stat(filepath.Join(to, "casadash.db")); err != nil {
		return errors.New("no database found")
	}
	return nil
}

// restoreData puts the backed-up files back, owned like the folder.
func restoreData(from, dataDir string) error {
	var uid, gid = -1, -1
	if fi, err := os.Stat(dataDir); err == nil {
		if st, ok := fi.Sys().(*syscall.Stat_t); ok {
			uid, gid = int(st.Uid), int(st.Gid)
		}
	}
	for _, n := range dbFiles {
		dst := filepath.Join(dataDir, n)
		_ = os.Remove(dst)
		src := filepath.Join(from, n)
		if _, err := os.Stat(src); err != nil {
			continue
		}
		if err := copyFile(src, dst, 0o640); err != nil {
			return err
		}
		if uid >= 0 {
			_ = os.Lchown(dst, uid, gid)
		}
	}
	return nil
}

func pruneBackups(dir string, keep int) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	sort.Slice(ents, func(i, j int) bool {
		a, _ := ents[i].Info()
		b, _ := ents[j].Info()
		return a != nil && b != nil && a.ModTime().After(b.ModTime())
	})
	for i, e := range ents {
		if i >= keep {
			_ = os.RemoveAll(filepath.Join(dir, e.Name()))
		}
	}
}

// copyFile copies src to dst through a temporary file (never through a
// link that may be waiting at dst).
func copyFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".tmp"
	_ = os.Remove(tmp)
	out, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, dst)
}

// installFile puts src at dst atomically (safe while dst runs).
func installFile(src, dst string) error {
	return copyFile(src, dst, 0o755)
}

// Newer reports whether version a ("v1.2.3") is newer than b. Anything
// that isn't a release version (e.g. "dev") is never newer and never older.
func Newer(a, b string) bool {
	pa, oka := parse(a)
	pb, okb := parse(b)
	if !oka || !okb {
		return false
	}
	for i := range pa {
		if pa[i] != pb[i] {
			return pa[i] > pb[i]
		}
	}
	return false
}

func parse(v string) ([3]int, bool) {
	var out [3]int
	if !versionRe.MatchString(v) {
		return out, false
	}
	for i, p := range strings.Split(v[1:], ".") {
		out[i], _ = strconv.Atoi(p)
	}
	return out, true
}
