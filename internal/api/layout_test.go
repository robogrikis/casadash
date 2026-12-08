package api

import (
	"testing"

	"github.com/robogrikis/casadash/internal/store"
)

func TestValidTileSizesAndWidgets(t *testing.T) {
	for _, tc := range []struct {
		in   store.Tile
		ok   bool
		size string
	}{
		{store.Tile{Name: "a"}, true, ""},
		{store.Tile{Name: "a", Size: "1x1"}, true, ""},
		{store.Tile{Name: "a", Size: "2x2"}, true, "2x2"},
		{store.Tile{Name: "a", Size: "5x1"}, false, ""},
		{store.Tile{Name: "a", Size: "2x"}, false, ""},
		{store.Tile{Widget: "host", Size: "3x2"}, true, "3x2"},
		{store.Tile{Widget: "plugin:wabc123"}, true, ""},
		{store.Tile{Widget: "plugin:../x"}, false, ""},
		{store.Tile{Widget: "docker"}, false, ""},
		{store.Tile{}, false, ""}, // an app needs a name
	} {
		tile := tc.in
		err := validTile(&tile)
		if (err == nil) != tc.ok {
			t.Errorf("%+v: err=%v, want ok=%v", tc.in, err, tc.ok)
			continue
		}
		if tc.ok && tile.Size != tc.size {
			t.Errorf("%+v: size %q, want %q", tc.in, tile.Size, tc.size)
		}
	}
	// a widget item never keeps a link or a ping target
	w := store.Tile{Widget: "pulse", URL: "http://192.168.1.10", StatusURL: "http://192.168.1.10", Ping: true}
	if err := validTile(&w); err != nil || w.URL != "" || w.StatusURL != "" || w.Ping {
		t.Fatalf("widget tile not cleaned: %+v %v", w, err)
	}
}
