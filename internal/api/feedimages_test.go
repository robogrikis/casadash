package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var pngBytes = append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{0}, 64)...)

// RSS cards: pictures are fetched by CasaDash, size-capped, checked from
// their bytes, served only for widgets the caller may see, and never from
// LAN addresses the user didn't type.
func TestWidgetImages(t *testing.T) {
	s := testServer(t)
	var feedURL string
	hits := map[string]int{}
	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits[r.URL.Path]++
		switch r.URL.Path {
		case "/rss":
			lan := strings.Replace(feedURL, "127.0.0.1", "localhost", 1)
			_, _ = w.Write([]byte(`<?xml version="1.0"?><rss version="2.0" xmlns:media="http://search.yahoo.com/mrss/"><channel><title>Pics</title>
<item><title>ok</title><link>https://news.example/1</link><enclosure type="image/png" url="` + feedURL + `/ok.png"/></item>
<item><title>big</title><link>https://news.example/2</link><media:thumbnail url="` + feedURL + `/big.jpg"/></item>
<item><title>svg</title><link>https://news.example/3</link><media:thumbnail url="` + feedURL + `/pic.svg"/></item>
<item><title>lan</title><link>https://news.example/4</link><media:thumbnail url="` + lan + `/ok.png"/></item>
<item><title>none</title><link>https://news.example/5</link></item>
</channel></rss>`))
		case "/ok.png":
			_, _ = w.Write(pngBytes)
		case "/big.jpg":
			_, _ = w.Write(append([]byte("\xff\xd8\xff"), make([]byte, maxImageSize+10)...))
		case "/pic.svg":
			w.Header().Set("Content-Type", "image/png") // lies: the bytes decide
			_, _ = w.Write([]byte(`<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"/>`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer feed.Close()
	feedURL = feed.URL
	installLight(t, s, "rss")
	mk := func(private bool) string {
		code, w := call(t, s.handleWidgetCreate, "POST", "/", map[string]any{"plugin": "rss", "private": private, "settings": map[string]any{"url": feed.URL + "/rss", "layout": "cards"}})
		if code != 201 {
			t.Fatalf("create: %d %v", code, w)
		}
		return w["id"].(string)
	}
	pub, priv := mk(false), mk(true)

	// the browser gets CasaDash addresses, never the picture's own
	req := httptest.NewRequest("GET", "/", nil)
	req.SetPathValue("id", pub)
	rec := httptest.NewRecorder()
	s.handleWidgetData(rec, req)
	if strings.Contains(rec.Body.String(), feed.URL) || strings.Contains(rec.Body.String(), "localhost") {
		t.Errorf("picture address sent to the browser: %s", rec.Body.String())
	}
	var res struct {
		Layout string
		Items  []struct{ Title, Image string }
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &res)
	if res.Layout != "cards" || len(res.Items) != 5 {
		t.Fatalf("widget data: %s", rec.Body.String())
	}
	img := map[string]string{}
	for _, it := range res.Items {
		img[it.Title] = it.Image
	}
	if img["none"] != "" || !strings.HasPrefix(img["ok"], "/api/widgets/plugin/"+pub+"/img/") {
		t.Fatalf("images: %v", img)
	}
	get := func(id, path string) *httptest.ResponseRecorder {
		hash := path[strings.LastIndex(path, "/")+1:]
		req := httptest.NewRequest("GET", path, nil)
		req.SetPathValue("id", id)
		req.SetPathValue("hash", hash)
		rec := httptest.NewRecorder()
		s.handleWidgetImage(rec, req)
		return rec
	}
	if r := get(pub, img["ok"]); r.Code != 200 || r.Header().Get("Content-Type") != "image/png" || !bytes.Equal(r.Body.Bytes(), pngBytes) {
		t.Errorf("ok picture: %d %q", r.Code, r.Header().Get("Content-Type"))
	} else if !strings.Contains(r.Header().Get("Content-Security-Policy"), "sandbox") {
		t.Error("picture served without CSP")
	}
	if r := get(pub, img["big"]); r.Code == 200 {
		t.Error("oversized picture served")
	}
	if r := get(pub, img["svg"]); r.Code == 200 {
		t.Error("SVG served as a picture")
	}
	if r := get(pub, img["lan"]); r.Code == 200 || hits["/ok.png"] != 1 {
		t.Errorf("picture fetched from a LAN host nobody typed: %d, hits %d", r.Code, hits["/ok.png"])
	}
	// a hash the widget doesn't show, a bad hash, a widget the visitor can't see
	if r := get(pub, "/x/"+imageHash(feed.URL+"/other.png")); r.Code != 404 {
		t.Errorf("unknown picture: %d", r.Code)
	}
	if r := get(pub, "/x/../../etc"); r.Code != 404 {
		t.Errorf("bad hash: %d", r.Code)
	}
	if r := get(priv, strings.Replace(img["ok"], pub, priv, 1)); r.Code != 404 {
		t.Errorf("visitor got a private widget's picture: %d", r.Code)
	}
	// cached: served again while the site is down, without a second fetch
	feed.Close()
	if r := get(pub, img["ok"]); r.Code != 200 || hits["/ok.png"] != 1 {
		t.Errorf("cached picture: %d, fetched %d times", r.Code, hits["/ok.png"])
	}
	if _, err := os.Stat(filepath.Join(s.dataDir, "images", img["ok"][strings.LastIndex(img["ok"], "/")+1:])); err != nil {
		t.Errorf("picture not cached on disk: %v", err)
	}
}

// Only public addresses for hosts the plugin wasn't given; a JSON plugin
// gets pictures only from hosts it may contact.
func TestImageHostRules(t *testing.T) {
	s := testServer(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(pngBytes) }))
	defer srv.Close()
	other := strings.Replace(srv.URL, "127.0.0.1", "localhost", 1) + "/a.png"
	dir := t.TempDir()
	ctx := context.Background()
	allowed := map[string]bool{strings.TrimPrefix(srv.URL, "http://"): true}
	if err := s.downloadImage(ctx, other, filepath.Join(dir, "1"), allowed, true); err == nil || !strings.Contains(err.Error(), "private") {
		t.Errorf("loopback host fetched: %v", err)
	}
	if err := s.downloadImage(ctx, other, filepath.Join(dir, "2"), allowed, false); err == nil || !strings.Contains(err.Error(), "may not load") {
		t.Errorf("JSON plugin picture from another host: %v", err)
	}
	if err := s.downloadImage(ctx, srv.URL+"/a.png", filepath.Join(dir, "3"), allowed, false); err != nil {
		t.Errorf("picture from the plugin's own host: %v", err)
	}
	for _, bad := range []string{"javascript:alert(1)", "data:image/png;base64,AAAA", "file:///etc/passwd", "http://u:p@img.example/a.png"} {
		if err := s.downloadImage(ctx, bad, filepath.Join(dir, "4"), allowed, true); err == nil {
			t.Errorf("%s fetched", bad)
		}
	}
	// with the address rule relaxed (as for a public host) the same fetch works
	s.feedImgs.addrOK = func(netip.Addr) bool { return true }
	if err := s.downloadImage(ctx, other, filepath.Join(dir, "5"), allowed, true); err != nil {
		t.Errorf("public host: %v", err)
	}
	for addr, want := range map[string]bool{"8.8.8.8": true, "2606:4700::1": true, "10.0.0.1": false, "192.168.1.5": false, "127.0.0.1": false,
		"169.254.169.254": false, "100.64.0.1": false, "0.0.0.0": false, "::1": false, "fd00::1": false, "fe80::1": false, "::ffff:192.168.1.1": false} {
		if publicAddr(netip.MustParseAddr(addr)) != want {
			t.Errorf("publicAddr(%s) != %v", addr, want)
		}
	}
}
