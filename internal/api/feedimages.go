package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/robogrikis/casadash/internal/plugins"
)

// Pictures in list widgets (RSS cards, posters) are fetched by the CasaDash
// server and kept in data/images, like named icons, so browsers never
// contact the sites behind a widget and cards still show when those are
// down. Browsers get /api/widgets/plugin/{id}/img/{hash} instead of the
// address; the server only fetches a picture that the widget's latest
// result holds, for someone who may see that widget.
//
// Rules for the fetch:
//   - http(s) only, no credentials, at most 3 redirects, 10 s, maxImageSize;
//   - only JPEG, PNG, GIF, WebP and AVIF, checked from the bytes (never SVG,
//     which can hold scripts);
//   - a host the plugin may contact (permissions.hosts, hosts the user
//     typed) may be on the LAN; any other host must resolve to public
//     addresses only, checked when connecting, so a feed can't point
//     CasaDash at a device on the LAN;
//   - pictures from other hosts are only fetched for feeds. A JSON plugin
//     reads services that may hold private data, so its pictures must come
//     from hosts it may contact, never from elsewhere.

const (
	maxImageSize   = 3 << 20
	imageMissTTL   = time.Hour
	imageCacheMax  = 200 << 20 // the folder is trimmed to this, oldest first
	imageKeep      = 30 * 24 * time.Hour
	imageFetches   = 4 // at the same time
	imagePruneEach = time.Hour
)

var imageHashRe = regexp.MustCompile(`^[0-9a-f]{32}$`)

// imageHash names a picture by its address.
func imageHash(src string) string {
	h := sha256.Sum256([]byte(src))
	return hex.EncodeToString(h[:16])
}

type feedImages struct {
	mu       sync.Mutex
	misses   map[string]time.Time
	inflight map[string]chan struct{}
	slots    chan struct{}
	pruned   time.Time
	// tests only: which addresses count as public
	addrOK func(netip.Addr) bool
}

// withImageLinks returns a copy of res whose item pictures point at
// CasaDash's cached copies.
func withImageLinks(res plugins.Result, widgetID string) plugins.Result {
	has := false
	for _, it := range res.Items {
		if it.Image != "" {
			has = true
			break
		}
	}
	if !has {
		return res
	}
	items := make([]plugins.Item, len(res.Items))
	copy(items, res.Items)
	for i := range items {
		if items[i].Image != "" {
			items[i].Image = "/api/widgets/plugin/" + url.PathEscape(widgetID) + "/img/" + imageHash(items[i].Image)
		}
	}
	res.Items = items
	return res
}

func (s *Server) handleWidgetImage(w http.ResponseWriter, r *http.Request) {
	hash := r.PathValue("hash")
	wd, p, ok := s.visibleWidget(r)
	if !ok || p.Manifest == nil || !imageHashRe.MatchString(hash) {
		http.NotFound(w, r)
		return
	}
	// only pictures the widget shows right now
	src := ""
	if res := s.plugEng.Peek(wd.ID); res != nil {
		for _, it := range res.Items {
			if it.Image != "" && imageHash(it.Image) == hash {
				src = it.Image
				break
			}
		}
	}
	if src == "" {
		http.NotFound(w, r)
		return
	}
	dir := filepath.Join(s.dataDir, "images")
	path := filepath.Join(dir, hash)
	if _, err := os.Stat(path); err != nil {
		allowed := plugins.AllowedHosts(p.Manifest, s.effective(s.loadPlugins(r.Context()), wd))
		anyHost := p.Manifest.Fetch != nil && p.Manifest.Fetch.Format == "feed"
		if err := s.fetchImage(r.Context(), src, path, allowed, anyHost); err != nil {
			code := http.StatusBadGateway
			if errors.Is(err, errNoImage) {
				code = http.StatusNotFound
			}
			msg := "picture unavailable"
			if s.isAuthed(r) {
				msg = err.Error()
			}
			http.Error(w, msg, code)
			return
		}
	}
	f, err := os.Open(path)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	head := make([]byte, 512)
	n, _ := io.ReadFull(f, head)
	ctype, ok := imageType(head[:n])
	if !ok {
		http.NotFound(w, r)
		return
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		http.NotFound(w, r)
		return
	}
	st, _ := f.Stat()
	h := w.Header()
	h.Set("Content-Type", ctype)
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "private, max-age=86400")
	http.ServeContent(w, r, "", st.ModTime(), f)
}

var errNoImage = errors.New("no such picture")

// imageType tells the picture format from its first bytes.
func imageType(b []byte) (string, bool) {
	switch {
	case bytes.HasPrefix(b, []byte("\xff\xd8\xff")):
		return "image/jpeg", true
	case bytes.HasPrefix(b, []byte("\x89PNG\r\n\x1a\n")):
		return "image/png", true
	case bytes.HasPrefix(b, []byte("GIF87a")), bytes.HasPrefix(b, []byte("GIF89a")):
		return "image/gif", true
	case len(b) >= 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP":
		return "image/webp", true
	case len(b) >= 12 && string(b[4:8]) == "ftyp" && (string(b[8:12]) == "avif" || string(b[8:12]) == "avis"):
		return "image/avif", true
	}
	return "", false
}

// fetchImage downloads one picture into path.
func (s *Server) fetchImage(ctx context.Context, src, path string, allowed map[string]bool, anyHost bool) error {
	c := &s.feedImgs
	hash := filepath.Base(path)
	c.mu.Lock()
	if c.misses == nil {
		c.misses = map[string]time.Time{}
		c.inflight = map[string]chan struct{}{}
		c.slots = make(chan struct{}, imageFetches)
	}
	if t, ok := c.misses[hash]; ok && time.Since(t) < imageMissTTL {
		c.mu.Unlock()
		return errNoImage
	}
	if ch := c.inflight[hash]; ch != nil { // someone else fetches it: wait
		c.mu.Unlock()
		select {
		case <-ch:
		case <-ctx.Done():
			return ctx.Err()
		}
		if _, err := os.Stat(path); err == nil {
			return nil
		}
		return errNoImage
	}
	done := make(chan struct{})
	c.inflight[hash] = done
	slots := c.slots
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.inflight, hash)
		c.mu.Unlock()
		close(done)
	}()
	select {
	case slots <- struct{}{}:
		defer func() { <-slots }()
	case <-ctx.Done():
		return ctx.Err()
	}

	err := s.downloadImage(ctx, src, path, allowed, anyHost)
	if err != nil && !errors.Is(err, context.Canceled) {
		c.mu.Lock()
		c.misses[hash] = time.Now()
		c.mu.Unlock()
		if !errors.Is(err, errNoImage) {
			log.Printf("picture %s: %v", hash[:8], err)
		}
		return err
	}
	if err == nil {
		s.pruneImages(filepath.Dir(path))
	}
	return err
}

func (s *Server) downloadImage(ctx context.Context, src, path string, allowed map[string]bool, anyHost bool) error {
	u, err := url.Parse(src)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return errNoImage
	}
	hostOK := func(u *url.URL) bool {
		return allowed[strings.ToLower(u.Host)] || allowed[strings.ToLower(u.Hostname())]
	}
	if !anyHost && !hostOK(u) {
		return fmt.Errorf("%w: this plugin may not load pictures from %s", errNoImage, u.Host)
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	client := s.imageClient(allowed)
	client.CheckRedirect = func(r *http.Request, via []*http.Request) error {
		if len(via) >= 3 {
			return errors.New("too many redirects")
		}
		if (r.URL.Scheme != "http" && r.URL.Scheme != "https") || r.URL.User != nil {
			return errors.New("redirect to a non-web address")
		}
		if !anyHost && !hostOK(r.URL) {
			return fmt.Errorf("redirect to %s is not allowed for this plugin", r.URL.Host)
		}
		return nil
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	req.Header.Set("User-Agent", "CasaDash")
	req.Header.Set("Accept", "image/avif,image/webp,image/png,image/jpeg,image/gif;q=0.9")
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("fetch failed: %w", unwrapErr(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone {
		return errNoImage
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s answered %s", resp.Request.URL.Host, resp.Status)
	}
	if resp.ContentLength > maxImageSize {
		return fmt.Errorf("%w: larger than %d MB", errNoImage, maxImageSize>>20)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxImageSize+1))
	if err != nil {
		return fmt.Errorf("reading picture: %w", err)
	}
	if len(data) > maxImageSize {
		return fmt.Errorf("%w: larger than %d MB", errNoImage, maxImageSize>>20)
	}
	if _, ok := imageType(data); !ok {
		return fmt.Errorf("%w: not a JPEG, PNG, GIF, WebP or AVIF picture", errNoImage)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// imageClient connects to hosts the plugin may contact as usual, and to
// any other host only if every address it resolves to is public. The check
// happens on the address actually dialled, so DNS can't swap it later.
func (s *Server) imageClient(allowed map[string]bool) *http.Client {
	addrOK := s.feedImgs.addrOK
	if addrOK == nil {
		addrOK = publicAddr
	}
	d := &net.Dialer{Timeout: 5 * time.Second}
	tr := &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			if allowed[strings.ToLower(host)] || allowed[strings.ToLower(addr)] {
				return d.DialContext(ctx, network, addr)
			}
			ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
			if err != nil {
				return nil, err
			}
			if len(ips) == 0 {
				return nil, fmt.Errorf("%s has no address", host)
			}
			for _, ip := range ips {
				if !addrOK(ip.Unmap()) {
					return nil, fmt.Errorf("%s is on a private network", host)
				}
			}
			var lastErr error
			for _, ip := range ips {
				c, err := d.DialContext(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
				if err == nil {
					return c, nil
				}
				lastErr = err
			}
			return nil, lastErr
		},
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: 10 * time.Second,
		MaxIdleConns:          4,
		IdleConnTimeout:       30 * time.Second,
	}
	return &http.Client{Transport: tr, Timeout: 10 * time.Second}
}

var cgnat = netip.MustParsePrefix("100.64.0.0/10")

// publicAddr reports whether an address is on the public internet.
func publicAddr(a netip.Addr) bool {
	a = a.Unmap()
	return a.IsValid() && a.IsGlobalUnicast() && !a.IsPrivate() && !a.IsLoopback() &&
		!a.IsLinkLocalUnicast() && !cgnat.Contains(a) && !(a.Is4() && a.As4()[0] == 0)
}

// pruneImages drops pictures older than imageKeep and, while the folder is
// larger than imageCacheMax, the oldest ones. At most once an hour.
func (s *Server) pruneImages(dir string) {
	c := &s.feedImgs
	c.mu.Lock()
	if time.Since(c.pruned) < imagePruneEach {
		c.mu.Unlock()
		return
	}
	c.pruned = time.Now()
	c.mu.Unlock()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	type file struct {
		path string
		size int64
		mod  time.Time
	}
	var files []file
	var total int64
	for _, e := range entries {
		if !imageHashRe.MatchString(e.Name()) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		p := filepath.Join(dir, e.Name())
		if time.Since(info.ModTime()) > imageKeep {
			os.Remove(p)
			continue
		}
		files = append(files, file{p, info.Size(), info.ModTime()})
		total += info.Size()
	}
	sort.Slice(files, func(i, j int) bool { return files[i].mod.Before(files[j].mod) })
	for _, f := range files {
		if total <= imageCacheMax {
			break
		}
		os.Remove(f.path)
		total -= f.size
	}
}
