// Command casadash serves the CasaDash homelab dashboard.
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"github.com/robogrikis/casadash/internal/agent"
	"github.com/robogrikis/casadash/internal/api"
	"github.com/robogrikis/casadash/internal/diag"
	"github.com/robogrikis/casadash/internal/health"
	"github.com/robogrikis/casadash/internal/hoststats"
	"github.com/robogrikis/casadash/internal/store"
	"github.com/robogrikis/casadash/internal/updater"
	"github.com/robogrikis/casadash/internal/webui"
)

// version is set at build time: -ldflags "-X main.version=v1.2.3".
var version = "dev"

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "agent":
			runAgent(os.Args[2:])
			return
		case "update-run":
			// started by casadash-update.service (root) when the dashboard
			// asks for an update; see internal/updater
			c := updater.Config{DataDir: env("CASADASH_DATA", "/var/lib/casadash"), Arch: runtime.GOARCH,
				HealthURL: updater.HealthURLFor(env("CASADASH_ADDR", ":3000"))}
			if err := updater.Run(context.Background(), c); err != nil {
				os.Exit(1)
			}
			return
		case "user":
			// owner recovery, on the server only (user.go)
			runUser(os.Args[2:])
			return
		case "token":
			b := make([]byte, 24)
			if _, err := rand.Read(b); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			fmt.Println(hex.EncodeToString(b))
			return
		}
	}
	addr := flag.String("addr", env("CASADASH_ADDR", ":3000"), "listen address")
	dataDir := flag.String("data", env("CASADASH_DATA", "./data/casadash"), "data directory (database, uploads)")
	procPath := flag.String("proc", env("CASADASH_PROC", "/proc"), "proc filesystem for host stats (mount the host's /proc here)")
	diskPath := flag.String("disk", env("CASADASH_DISK", "/"), "path whose filesystem usage the host widget shows")
	pingEvery := flag.Duration("ping-interval", 30*time.Second, "tile health check interval")
	secure := flag.Bool("secure-cookie", os.Getenv("CASADASH_SECURE_COOKIE") == "1", "mark session cookie Secure (set when served over HTTPS)")
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Parse()
	if *showVersion {
		fmt.Println(version)
		return
	}

	// keep recent log lines for the diagnostics report (slog's default handler writes through log)
	logs := diag.NewRing(300)
	log.SetOutput(io.MultiWriter(os.Stderr, logs))

	if err := os.MkdirAll(*dataDir, 0o755); err != nil {
		slog.Error("data dir", "err", err)
		os.Exit(1)
	}
	st, err := store.Open(filepath.Join(*dataDir, "casadash.db"))
	if err != nil {
		slog.Error("open database", "err", err)
		os.Exit(1)
	}
	defer st.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pinger := health.New(func(ctx context.Context) ([]health.Target, error) {
		tiles, err := st.Tiles(ctx)
		if err != nil {
			return nil, err
		}
		var out []health.Target
		for _, t := range tiles {
			if !t.Ping {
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
		return out, nil
	}, *pingEvery)
	go pinger.Run(ctx)

	srv, err := api.New(api.Options{
		Store: st, Pinger: pinger, Host: hoststats.New(*procPath, *diskPath),
		DataDir: *dataDir, Web: webui.FS(), SecureCookie: *secure, Version: version, Logs: logs,
		Starter: true, UpdaterDir: env("CASADASH_UPDATER_DIR", "/var/lib/casadash-update"),
	})
	if err != nil {
		slog.Error("init", "err", err)
		os.Exit(1)
	}

	go srv.RunNotifier(ctx)

	hs := &http.Server{
		Addr:              *addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = hs.Shutdown(sctx)
	}()
	slog.Info("CasaDash listening", "version", version, "addr", *addr, "data", *dataDir)
	if err := hs.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		slog.Error("serve", "err", err)
		os.Exit(1)
	}
}

// runAgent runs the Docker agent: `casadash agent` on a machine with Docker.
func runAgent(args []string) {
	fs := flag.NewFlagSet("agent", flag.ExitOnError)
	addr := fs.String("addr", env("CASADASH_AGENT_ADDR", ":9380"), "listen address")
	dockerEP := fs.String("docker", env("CASADASH_DOCKER", "unix:///var/run/docker.sock"), "Docker API endpoint")
	token := fs.String("token", "", "shared token (prefer the CASADASH_AGENT_TOKEN environment variable)")
	fs.Usage = func() {
		fmt.Fprintln(os.Stderr, "Usage: casadash agent [flags]\n\nLets a CasaDash server list this host's containers and start/stop/restart them.\nNothing else (create, exec, images, volumes, ...) is allowed. Requires a token:\n  CASADASH_AGENT_TOKEN=$(casadash token) casadash agent")
		fmt.Fprintln(os.Stderr)
		fs.PrintDefaults()
	}
	_ = fs.Parse(args)
	tok := *token
	if tok == "" {
		tok = os.Getenv("CASADASH_AGENT_TOKEN")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := agent.Run(ctx, *addr, *dockerEP, tok); err != nil {
		slog.Error("agent", "err", err)
		os.Exit(1)
	}
}
