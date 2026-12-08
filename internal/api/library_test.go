package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/robogrikis/casadash/internal/media"
	"github.com/robogrikis/casadash/internal/store"
)

func listUploads(t *testing.T, s *Server) []any {
	t.Helper()
	req := httptest.NewRequest("GET", "/api/uploads", nil)
	rec := httptest.NewRecorder()
	s.handleUploadList(rec, req)
	var out []any
	if err := jsonUnmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	return out
}

// Uploaded videos lose their sound track (the picture is untouched), so
// browsers don't list the wallpaper as playing media.
func TestUploadRemovesSound(t *testing.T) {
	s := testServer(t)
	b, err := os.ReadFile("../media/testdata/sound-faststart.mp4")
	if err != nil {
		t.Fatal(err)
	}
	code, url := upload(t, s, "?kind=wallpaper", "clip.mp4", b)
	if code != 201 {
		t.Fatalf("%d %s", code, url)
	}
	info, err := media.Probe(filepath.Join(s.uploadDir, filepath.Base(url)))
	if err != nil || info.Sound || info.Codec != "avc1" {
		t.Errorf("after upload: %+v %v", info, err)
	}
}

func TestMediaLibrary(t *testing.T) {
	s := testServer(t)
	ctx := context.Background()
	png := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 100)...)
	_, wall := upload(t, s, "", "wall.png", png)
	_, icon := upload(t, s, "", "icon.png", png)
	_, spare := upload(t, s, "", "spare.png", png)
	// an older video with sound, uploaded before CasaDash removed it
	video := "0123456789abcdef01234567.mov"
	b, _ := os.ReadFile("../media/testdata/sound-end.mov")
	_ = os.WriteFile(filepath.Join(s.uploadDir, video), b, 0o644)

	st := s.loadSettings(ctx)
	st.Appearance.Wallpaper = "/uploads/" + video
	st.Appearance.Fallback = wall
	_ = s.store.SetJSON(ctx, "settings", st)
	g, _ := s.store.CreateGroup(ctx, 1, "Media")
	_, _ = s.store.CreateTile(ctx, store.Tile{GroupID: g.ID, Name: "Jellyfin", Icon: icon})

	files := listUploads(t, s)
	if len(files) != 4 {
		t.Fatalf("files: %v", files)
	}
	used := map[string]string{}
	for _, f := range files {
		m := f.(map[string]any)
		var u []string
		for _, x := range m["usedBy"].([]any) {
			u = append(u, x.(string))
		}
		used[m["url"].(string)] = strings.Join(u, ",")
		if m["name"] == video && (m["kind"] != "video" || m["video"].(map[string]any)["sound"] != true) {
			t.Errorf("video entry: %v", m)
		}
	}
	if used[wall] != "Wallpaper when video is off" || used[icon] != "App: Jellyfin" || used[spare] != "" || used["/uploads/"+video] != "Wallpaper" {
		t.Errorf("used by: %v", used)
	}

	del := func(name string) int {
		code, _ := call(t, s.handleUploadDelete, "DELETE", "/", nil, "name", name)
		return code
	}
	if del(filepath.Base(icon)) != 409 {
		t.Error("deleted a file still in use")
	}
	if del("../casadash.db") != 400 || del(".hidden.png") != 400 {
		t.Error("path outside the uploads accepted")
	}
	if del(filepath.Base(spare)) != 200 {
		t.Error("unused file not deleted")
	}
	if _, err := os.Stat(filepath.Join(s.uploadDir, filepath.Base(spare))); err == nil {
		t.Error("file still there")
	}

	// removing the sound of the old video: new name, wallpaper follows, old file gone
	code, out := call(t, s.handleUploadMute, "POST", "/", nil, "name", video)
	newURL, _ := out["url"].(string)
	if code != 200 || out["changed"] != true || newURL == "/uploads/"+video {
		t.Fatalf("mute: %d %v", code, out)
	}
	if s.loadSettings(ctx).Appearance.Wallpaper != newURL {
		t.Error("wallpaper not moved to the muted copy")
	}
	if _, err := os.Stat(filepath.Join(s.uploadDir, video)); err == nil {
		t.Error("old video kept")
	}
	if info, _ := media.Probe(filepath.Join(s.uploadDir, filepath.Base(newURL))); info.Sound {
		t.Error("still has sound")
	}
}

func TestWeather(t *testing.T) {
	var hits atomic.Int32
	om := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.URL.Path == "/geo" {
			_, _ = w.Write([]byte(`{"results":[{"name":"Vilnius","admin1":"Vilnius","country":"Lithuania","latitude":54.687,"longitude":25.28}]}`))
			return
		}
		if r.URL.Query().Get("latitude") != "54.687" || r.URL.Query().Get("temperature_unit") != "" {
			w.WriteHeader(400)
			return
		}
		_, _ = w.Write([]byte(`{"current":{"temperature_2m":-3.24,"weather_code":71,"is_day":0},"daily":{"temperature_2m_max":[-1.05],"temperature_2m_min":[-6.5]}}`))
	}))
	defer om.Close()
	s := testServer(t)
	s.weatherURL, s.geoURL = om.URL+"/forecast", om.URL+"/geo"
	ctx := context.Background()

	if code, _ := call(t, s.handleWeather, "GET", "/", nil); code != 404 {
		t.Errorf("weather on by default: %d", code)
	}
	_, places := callList(t, s.handleWeatherPlaces, "/?q=Vilnius")
	if len(places) != 1 || places[0].(map[string]any)["lat"] != 54.687 {
		t.Fatalf("places: %v", places)
	}
	st := s.loadSettings(ctx)
	st.Weather = Weather{Enabled: true, Place: "Vilnius", Lat: 54.687, Lon: 25.28, Units: "celsius"}
	st.normalize(st)
	_ = s.store.SetJSON(ctx, "settings", st)
	for range 3 {
		code, out := call(t, s.handleWeather, "GET", "/", nil)
		if code != 200 || out["temp"] != -3.2 || out["code"] != 71.0 || out["low"] != -6.5 || out["day"] != false {
			t.Fatalf("%d %v", code, out)
		}
		if out["place"] != nil {
			t.Error("place shown to a visitor")
		}
	}
	if n := hits.Load(); n != 2 { // one place search, one forecast
		t.Errorf("Open-Meteo asked %d times", n)
	}
	if pub := st.public(); pub.Weather.Lat != 0 || pub.Weather.Place != "" {
		t.Errorf("visitors get the location: %+v", pub.Weather)
	}
	// no place picked: stays off
	st.Weather = Weather{Enabled: true}
	st.normalize(st)
	if st.Weather.Enabled {
		t.Error("weather on without a place")
	}
	// a video can't be the fallback for a video
	st.Appearance.Fallback = "/uploads/x.mp4"
	st.normalize(st)
	if st.Appearance.Fallback != "" {
		t.Error("video accepted as fallback")
	}
}

func callList(t *testing.T, h http.HandlerFunc, target string) (int, []any) {
	t.Helper()
	req := httptest.NewRequest("GET", target, nil)
	rec := httptest.NewRecorder()
	h(rec, req)
	var out []any
	_ = jsonUnmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func jsonUnmarshal(b []byte, v any) error { return json.Unmarshal(b, v) }
