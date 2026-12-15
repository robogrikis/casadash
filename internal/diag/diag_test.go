package diag

import (
	"fmt"
	"strings"
	"testing"
)

func TestRingKeepsLastLines(t *testing.T) {
	r := NewRing(3)
	for i := 1; i <= 5; i++ {
		fmt.Fprintf(r, "line %d\n", i)
	}
	r.Write([]byte("half"))
	r.Write([]byte(" a line\n"))
	got := strings.Join(r.Lines(), "|")
	if got != "line 4|line 5|half a line" {
		t.Fatalf("got %q", got)
	}
}

func TestRedactor(t *testing.T) {
	r := NewRedactor()
	r.Address("http://pulse.example.lan:7655")
	r.Address("192.168.1.20")
	r.Address("pve")
	r.Secret("0123456789abcdef-test")
	r.Keep("api.example.com")

	in := strings.Join([]string{
		`Get "http://pulse.example.lan:7655/api/state?token=0123456789abcdef-test": dial tcp 192.168.1.20:7655: connect: connection refused`,
		`dial tcp: lookup other.example.net on 127.0.0.11:53: no such host`,
		`fetch https://admin:pw@203.0.113.9/x and https://api.example.com/v1 and http://[fd00::1]:80/`,
		`node pve is up; pve. ok; pveproxy and x.pve.lan stay`,
		`mail someone@example.org at 12:30:45, v1.2 and plugin.go:42`,
		`data=/home/jdoe/casadash and C:\Users\jdoe\x`,
		`Authorization: Bearer cdt_abcdefgh234567test`,
	}, "\n")
	out := r.Clean(in)
	for _, leak := range []string{"pulse.example.lan", "192.168.1.20", "0123456789abcdef-test", "other.example.net", "203.0.113.9", "admin:pw", "fd00::1", "someone@example.org", "node pve ", "jdoe", "cdt_abcdefgh"} {
		if strings.Contains(out, leak) {
			t.Errorf("%q leaked:\n%s", leak, out)
		}
	}
	for _, keep := range []string{"127.0.0.11:53", "api.example.com", "12:30:45", "plugin.go:42", "pveproxy", "••••", "<host-1>", "<lan-ip-1>", "<ip-1>", "<email>", "/home/<user>/casadash"} {
		if !strings.Contains(out, keep) {
			t.Errorf("%q missing:\n%s", keep, out)
		}
	}
	// the same address keeps its placeholder
	if a, b := r.Clean("http://pulse.example.lan/"), r.Clean("pulse.example.lan"); !strings.Contains(a, "<host-1>") || b != "<host-1>" {
		t.Errorf("not stable: %q %q", a, b)
	}
}
