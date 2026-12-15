package health

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// TestFails: failed checks in a row are counted, and a good one resets
// the count (apps set to hide while down use it).
func TestFails(t *testing.T) {
	up := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !up {
			w.WriteHeader(http.StatusBadGateway)
		}
	}))
	defer srv.Close()
	p := New(func(context.Context) ([]Target, error) { return []Target{{ID: 1, URL: srv.URL}}, nil }, time.Hour)
	ctx := context.Background()
	for i, want := range []int{1, 2, 3} {
		p.round(ctx)
		if r := p.Results()[1]; r.Up || r.Fails != want {
			t.Fatalf("round %d: %+v", i, r)
		}
	}
	up = true
	p.round(ctx)
	if r := p.Results()[1]; !r.Up || r.Fails != 0 {
		t.Fatalf("back up: %+v", r)
	}
}
