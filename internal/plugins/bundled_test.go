package plugins

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	bundled "github.com/robogrikis/casadash/plugins"
)

// Each bundled app plugin runs against a fake server that answers like the
// real API (trimmed sample responses), checks the key is sent where the API
// expects it, and checks what the widget shows.
func TestBundledAppPlugins(t *testing.T) {
	const key = "0123456789abcdef-test"
	cases := []struct {
		id, path, resp string
		auth           func(r *http.Request) bool
		want           []string // stat values or item titles/meta, in order
	}{
		{"jellyfin", "/Items/Counts", `{"MovieCount":1234,"SeriesCount":56,"EpisodeCount":7890,"SongCount":0}`,
			func(r *http.Request) bool { return r.Header.Get("Authorization") == `MediaBrowser Token="`+key+`"` },
			[]string{"1,234", "56", "7,890", "0"}},
		{"radarr", "/api/v3/queue", `{"totalRecords":1,"records":[{"movie":{"title":"Big Buck Bunny"},"status":"downloading","timeleft":"00:12:00"}]}`,
			func(r *http.Request) bool {
				return r.Header.Get("X-Api-Key") == key && r.URL.Query().Get("includeMovie") == "true"
			},
			[]string{"Big Buck Bunny", "downloading 00:12:00"}},
		{"sonarr", "/api/v3/queue", `{"records":[{"series":{"title":"Example Show"},"episode":{"seasonNumber":2,"episodeNumber":5},"status":"queued","timeleft":""}]}`,
			func(r *http.Request) bool { return r.Header.Get("X-Api-Key") == key },
			[]string{"Example Show S2E5", "queued"}},
		{"overseerr", "/api/v1/request/count", `{"total":40,"movie":30,"tv":10,"pending":2,"approved":5,"declined":1,"processing":3,"available":34}`,
			func(r *http.Request) bool { return r.Header.Get("X-Api-Key") == key },
			[]string{"2", "3", "34", "40"}},
		{"immich", "/api/server/statistics", `{"photos":12000,"videos":345,"usage":53687091200,"usageByUser":[]}`,
			func(r *http.Request) bool { return r.Header.Get("x-api-key") == key },
			[]string{"12,000", "345", "50.0 GB"}},
		{"sabnzbd", "/api", `{"queue":{"status":"Downloading","kbpersec":"2048","sizeleft":"1.2 GB","timeleft":"0:10:00","noofslots":3}}`,
			func(r *http.Request) bool {
				q := r.URL.Query()
				return q.Get("apikey") == key && q.Get("mode") == "queue" && q.Get("output") == "json"
			},
			[]string{"Downloading", "2,048 KB/s", "1.2 GB", "0:10:00", "3"}},
	}
	pkgs, err := LoadCatalog(bundled.FS)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]*Manifest{}
	for _, p := range pkgs {
		byID[p.Manifest.ID] = p.Manifest
	}
	for _, tc := range cases {
		t.Run(tc.id, func(t *testing.T) {
			m := byID[tc.id]
			if m == nil {
				t.Fatal("not bundled")
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != tc.path || !tc.auth(r) {
					http.Error(w, "unauthorized", http.StatusUnauthorized)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tc.resp))
			}))
			defer srv.Close()
			// a trailing slash on the address must not break the path
			s, err := m.CleanSettings(map[string]any{"url": srv.URL + "/", "apiKey": key})
			if err != nil {
				t.Fatal(err)
			}
			res, err := engine().Run(context.Background(), m, s)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, st := range res.Stats {
				got = append(got, st.Value)
			}
			for _, it := range res.Items {
				got = append(got, it.Title, strings.TrimSpace(it.Meta))
				if !strings.HasPrefix(it.Link, srv.URL+"/activity/queue") {
					t.Errorf("link %q", it.Link)
				}
			}
			if strings.Join(got, "|") != strings.Join(tc.want, "|") {
				t.Errorf("got %q\nwant %q", got, tc.want)
			}
		})
	}
}
