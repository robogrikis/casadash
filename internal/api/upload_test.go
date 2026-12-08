package api

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func upload(t *testing.T, s *Server, query, filename string, data []byte) (int, string) {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, _ := mw.CreateFormFile("file", filename)
	_, _ = fw.Write(data)
	_ = mw.Close()
	req := httptest.NewRequest("POST", "/api/upload"+query, &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rec := httptest.NewRecorder()
	s.handleUpload(rec, req)
	var out struct{ URL, Error string }
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out.URL + out.Error
}

func box(brand string) []byte {
	b := append([]byte{0, 0, 0, 0x20}, []byte("ftyp"+brand)...)
	return append(b, make([]byte, 600)...)
}

func TestUploadVideoWallpaper(t *testing.T) {
	dir := t.TempDir()
	s := &Server{uploadDir: dir}
	png := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 100)...)
	webm := append([]byte{0x1A, 0x45, 0xDF, 0xA3}, make([]byte, 600)...)

	cases := []struct {
		query, name string
		data        []byte
		code        int
		ext         string
	}{
		{"", "a.png", png, 201, ".png"},
		{"?kind=wallpaper", "a.png", png, 201, ".png"},
		{"?kind=wallpaper", "a.mp4", box("isom"), 201, ".mp4"},
		{"?kind=wallpaper", "a.mov", box("qt  "), 201, ".mov"},
		{"?kind=wallpaper", "a.webm", webm, 201, ".webm"},
		{"", "a.mp4", box("isom"), 400, ""},                            // videos only as wallpaper
		{"?kind=wallpaper", "a.mp4", []byte("#!/bin/sh\nrm"), 400, ""}, // name doesn't matter
		{"?kind=wallpaper", "x.html", []byte("<html><script>"), 400, ""},
	}
	for _, c := range cases {
		code, got := upload(t, s, c.query, c.name, c.data)
		if code != c.code || (c.ext != "" && !strings.HasSuffix(got, c.ext)) {
			t.Errorf("%s %s: got %d %q, want %d %s", c.query, c.name, code, got, c.code, c.ext)
		}
	}

	// size limits: images stay at 10 MB even as wallpaper
	big := append(append([]byte{}, png...), make([]byte, maxUpload)...)
	if code, msg := upload(t, s, "?kind=wallpaper", "big.png", big); code != 400 || !strings.Contains(msg, "too large") {
		t.Errorf("oversized image: %d %s", code, msg)
	}
	bigVideo := append(box("isom"), make([]byte, maxUpload)...)
	if code, msg := upload(t, s, "?kind=wallpaper", "big.mp4", bigVideo); code != 201 {
		t.Errorf("11 MB video should be accepted: %d %s", code, msg)
	}
	files, _ := os.ReadDir(dir)
	if len(files) != 6 {
		t.Errorf("want 6 stored files (rejected ones removed), got %d", len(files))
	}

	// served with a video content type and range support
	var mp4 string
	for _, f := range files {
		if strings.HasSuffix(f.Name(), ".mp4") {
			mp4 = f.Name()
		}
	}
	req := httptest.NewRequest("GET", "/uploads/"+mp4, nil)
	req.Header.Set("Range", "bytes=0-9")
	rec := httptest.NewRecorder()
	s.handleUploads(rec, req)
	if rec.Code != http.StatusPartialContent || rec.Header().Get("Content-Type") != "video/mp4" || rec.Body.Len() != 10 {
		t.Errorf("serve: %d %q %d", rec.Code, rec.Header().Get("Content-Type"), rec.Body.Len())
	}
}
