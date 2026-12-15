package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fake: a GitHub release folder, systemctl and CasaDash binaries that are
// text files saying their version and whether they start.
type fake struct {
	t        *testing.T
	dir      string
	c        Config
	files    map[string]string // release files by version/name
	running  bool
	calls    []string
	healthOK func() bool
}

func newFake(t *testing.T) *fake {
	f := &fake{t: t, dir: t.TempDir(), files: map[string]string{}}
	rel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, ok := f.files[strings.TrimPrefix(r.URL.Path, "/")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(b))
	}))
	t.Cleanup(rel.Close)
	health := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !f.running || !f.healthOK() {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	t.Cleanup(health.Close)
	// the installed binary answers health checks if it says "good"
	f.healthOK = func() bool {
		b, _ := os.ReadFile(f.c.Bin)
		return strings.Contains(string(b), "good")
	}
	f.c = Config{
		DataDir: filepath.Join(f.dir, "data"), StateDir: filepath.Join(f.dir, "update"), Bin: filepath.Join(f.dir, "bin", "casadash"),
		Arch: "amd64", Releases: rel.URL, HealthURL: health.URL, Wait: 300 * time.Millisecond, Poll: 20 * time.Millisecond,
		Systemctl: func(_ context.Context, args ...string) error {
			f.calls = append(f.calls, strings.Join(args, " "))
			f.running = args[0] == "start"
			return nil
		},
		Version: func(_ context.Context, bin string) (string, error) {
			b, err := os.ReadFile(bin)
			return strings.Fields(string(b))[0], err
		},
	}
	for _, d := range []string{f.c.DataDir, filepath.Dir(f.c.Bin)} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write(t, f.c.Bin, "v0.15.1 good")
	write(t, filepath.Join(f.c.DataDir, "casadash.db"), "old data")
	write(t, filepath.Join(f.c.DataDir, "casadash.db-wal"), "old wal")
	f.running = true
	return f
}

func write(t *testing.T, p, s string) {
	t.Helper()
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// release publishes a binary with a correct SHA256SUMS.
func (f *fake) release(version, content string) {
	sum := sha256.Sum256([]byte(content))
	f.files[version+"/casadash-linux-amd64"] = content
	f.files[version+"/SHA256SUMS"] = hex.EncodeToString(sum[:]) + "  casadash-linux-amd64\n" + strings.Repeat("0", 64) + "  casadash-linux-arm64\n"
}

func (f *fake) ask(version string) {
	f.t.Helper()
	if err := WriteRequest(f.c.DataDir, version); err != nil {
		f.t.Fatal(err)
	}
}

func TestUpdate(t *testing.T) {
	ctx := context.Background()

	t.Run("nothing asked", func(t *testing.T) {
		f := newFake(t)
		if err := Run(ctx, f.c); err != nil || len(f.calls) != 0 || ReadStatus(f.c.StateDir) != nil {
			t.Fatalf("%v %v", err, f.calls)
		}
	})

	t.Run("updates, backs up and keeps the old binary", func(t *testing.T) {
		f := newFake(t)
		f.release("v0.16.0", "v0.16.0 good")
		f.ask("v0.16.0")
		if err := WriteRequest(f.c.DataDir, "v0.16.0"); err == nil {
			t.Fatal("a second request was accepted while one waits")
		}
		f.c.Systemctl = func(_ context.Context, args ...string) error {
			// the database is copied only while CasaDash is stopped
			if args[0] == "start" {
				if _, err := os.Stat(f.c.Bin + ".old"); err != nil {
					t.Fatal("started before keeping the old binary")
				}
			}
			f.calls = append(f.calls, strings.Join(args, " "))
			f.running = args[0] == "start"
			return nil
		}
		if err := Run(ctx, f.c); err != nil {
			t.Fatal(err)
		}
		st := ReadStatus(f.c.StateDir)
		if st == nil || st.State != "done" || st.From != "v0.15.1" || st.To != "v0.16.0" || st.Finished.IsZero() {
			t.Fatalf("status: %+v", st)
		}
		if read(t, f.c.Bin) != "v0.16.0 good" || read(t, f.c.Bin+".old") != "v0.15.1 good" {
			t.Fatal("binaries not as expected")
		}
		if read(t, filepath.Join(st.Backup, "casadash.db")) != "old data" || read(t, filepath.Join(st.Backup, "casadash.db-wal")) != "old wal" {
			t.Fatal("database not backed up")
		}
		if fi, _ := os.Stat(st.Backup); fi.Mode().Perm() != 0o700 {
			t.Fatalf("backup folder is %v", fi.Mode())
		}
		if strings.Join(f.calls, ",") != "stop casadash.service,start casadash.service" {
			t.Fatalf("systemctl: %v", f.calls)
		}
		if _, err := os.Stat(filepath.Join(f.c.DataDir, RequestFile)); err == nil {
			t.Fatal("request not removed")
		}
	})

	t.Run("a bad checksum changes nothing", func(t *testing.T) {
		f := newFake(t)
		f.release("v0.16.0", "v0.16.0 good")
		f.files["v0.16.0/casadash-linux-amd64"] = "v0.16.0 good but tampered"
		f.ask("v0.16.0")
		if err := Run(ctx, f.c); err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
			t.Fatalf("err %v", err)
		}
		if st := ReadStatus(f.c.StateDir); st.State != "failed" || !strings.Contains(st.Message, "nothing changed") {
			t.Fatalf("status %+v", st)
		}
		if read(t, f.c.Bin) != "v0.15.1 good" || len(f.calls) != 0 {
			t.Fatalf("something changed: %v", f.calls)
		}
	})

	t.Run("no downgrade, no reinstall", func(t *testing.T) {
		for _, v := range []string{"v0.15.1", "v0.9.0"} {
			f := newFake(t)
			f.release(v, v+" good")
			f.ask(v)
			if err := Run(ctx, f.c); err == nil || !strings.Contains(err.Error(), "not newer") || len(f.calls) != 0 {
				t.Fatalf("%s: %v %v", v, err, f.calls)
			}
		}
	})

	t.Run("a request that is a link or nonsense is refused", func(t *testing.T) {
		f := newFake(t)
		secret := filepath.Join(f.dir, "secret")
		write(t, secret, `{"version":"v0.16.0"}`)
		if err := os.Symlink(secret, filepath.Join(f.c.DataDir, RequestFile)); err != nil {
			t.Fatal(err)
		}
		if err := Run(ctx, f.c); err == nil || len(f.calls) != 0 {
			t.Fatalf("followed a link: %v", err)
		}
		if _, err := os.Lstat(filepath.Join(f.c.DataDir, RequestFile)); err == nil {
			t.Fatal("link not removed")
		}
		if err := WriteRequest(f.c.DataDir, "v0.16.0; rm -rf /"); err == nil {
			t.Fatal("bad version accepted")
		}
		write(t, filepath.Join(f.c.DataDir, RequestFile), `{"version":"../../etc"}`)
		if err := Run(ctx, f.c); err == nil || len(f.calls) != 0 {
			t.Fatalf("nonsense accepted: %v", err)
		}
	})

	t.Run("a version that doesn't start is rolled back", func(t *testing.T) {
		f := newFake(t)
		f.release("v0.16.0", "v0.16.0 broken")
		f.ask("v0.16.0")
		// the new version changes the database before failing
		f.c.Systemctl = func(_ context.Context, args ...string) error {
			f.calls = append(f.calls, strings.Join(args, " "))
			f.running = args[0] == "start"
			if f.running && strings.Contains(read(t, f.c.Bin), "broken") {
				write(t, filepath.Join(f.c.DataDir, "casadash.db"), "migrated")
			}
			return nil
		}
		err := Run(ctx, f.c)
		if err == nil || !strings.Contains(err.Error(), "are back") {
			t.Fatalf("err %v", err)
		}
		st := ReadStatus(f.c.StateDir)
		if st.State != "rolledback" {
			t.Fatalf("status %+v", st)
		}
		if read(t, f.c.Bin) != "v0.15.1 good" || read(t, filepath.Join(f.c.DataDir, "casadash.db")) != "old data" || !f.running {
			t.Fatal("not rolled back")
		}
	})

	t.Run("a download that doesn't say its version changes nothing", func(t *testing.T) {
		f := newFake(t)
		f.release("v0.16.0", "v0.17.0 good")
		f.ask("v0.16.0")
		if err := Run(ctx, f.c); err == nil || len(f.calls) != 0 || read(t, f.c.Bin) != "v0.15.1 good" {
			t.Fatalf("%v %v", err, f.calls)
		}
	})
}

func TestNewer(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{{"v0.16.0", "v0.15.1", true}, {"v0.15.1", "v0.15.1", false}, {"v0.9.0", "v0.15.1", false}, {"v1.0.0", "v0.99.99", true}, {"v0.16.0", "dev", false}, {"latest", "v0.1.0", false}} {
		if got := Newer(c.a, c.b); got != c.want {
			t.Errorf("Newer(%s, %s) = %v", c.a, c.b, got)
		}
	}
}

func TestHealthURLFor(t *testing.T) {
	for in, want := range map[string]string{":3000": "http://127.0.0.1:3000/api/health", "0.0.0.0:8080": "http://127.0.0.1:8080/api/health", "": "http://127.0.0.1:3000/api/health"} {
		if got := HealthURLFor(in); got != want {
			t.Errorf("%q: %s", in, got)
		}
	}
}
