package pulse

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// Shape of current Pulse (StateFrontend): unified resources + activeAlerts.
const stateResources = `{
 "lastUpdate": 1796000000000,
 "connectionHealth": {"pve": true},
 "activeAlerts": [
   {"id":"a1","type":"cpu","level":"warning","resourceId":"r-ct","resourceName":"docker-lxc","message":"CPU at 91%","startTime":"2026-12-08T10:00:00Z"},
   {"id":"a2","type":"offline","level":"critical","resourceId":"r-vm2","resourceName":"windows","message":"Guest is down","summary":"windows is offline"}
 ],
 "resources": [
   {"id":"r-node","type":"node","name":"pve","displayName":"pve","status":"online",
    "cpu":{"current":23.4},"memory":{"current":64,"used":41000,"total":64000},"disk":{"current":38,"used":38,"total":100},"uptime":1209600},
   {"id":"r-vm","type":"vm","name":"home-assistant","parentId":"r-node","status":"running","cpu":{"current":4}},
   {"id":"r-vm2","type":"vm","name":"windows","parentId":"r-node","status":"stopped"},
   {"id":"r-ct","type":"system-container","name":"docker-lxc","parentName":"pve","status":"running","cpu":{"current":18},"memory":{"current":46}},
   {"id":"r-dh","type":"docker-host","name":"docker-lxc","status":"online","cpu":{"current":12.5}},
   {"id":"r-dc","type":"app-container","technology":"docker","name":"jellyfin","parentId":"r-dh","status":"running"},
   {"id":"r-st","type":"storage","name":"local-lvm","status":"available","disk":{"used":30,"total":120}},
   {"id":"r-img","type":"docker-image","name":"nginx:latest","parentId":"r-dh","status":"online"},
   {"id":"r-net","type":"docker-network","name":"bridge","parentId":"r-dh","status":"online"},
   {"id":"r-vol","type":"docker-volume","name":"data","parentId":"r-dh","status":"online"}
 ]
}`

func parse(t *testing.T, s string) *Data {
	t.Helper()
	var raw map[string]any
	if err := json.Unmarshal([]byte(s), &raw); err != nil {
		t.Fatal(err)
	}
	return Parse(raw)
}

func TestParseResources(t *testing.T) {
	d := parse(t, stateResources)
	if d.Format != "resources" || len(d.Resources) != 7 {
		t.Fatalf("format=%s n=%d", d.Format, len(d.Resources))
	}
	if c := d.Counts["docker"]; c.Total != 1 {
		t.Errorf("Docker images, networks or volumes counted as containers: %+v", c)
	}
	by := map[string]Resource{}
	for _, r := range d.Resources {
		by[r.ID] = r
	}
	n := by["r-node"]
	if n.Kind != "node" || !n.Up || n.CPU != 23.4 || n.MemPct != 64.1 || n.DiskPct != 38 || n.MemTotal != 64000 {
		t.Errorf("node: %+v", n)
	}
	if v := by["r-vm"]; v.Kind != "vm" || v.Parent != "pve" || !v.Up {
		t.Errorf("vm parent from parentId: %+v", v)
	}
	if v := by["r-vm2"]; v.Up || v.CPU != -1 {
		t.Errorf("stopped vm: %+v", v)
	}
	if c := by["r-ct"]; c.Kind != "lxc" || c.MemPct != 46 {
		t.Errorf("lxc (memory from current): %+v", c)
	}
	if k := by["r-dh"].Kind; k != "docker-host" {
		t.Errorf("docker host kind %q", k)
	}
	if c := by["r-dc"]; c.Kind != "docker" || c.Parent != "docker-lxc" {
		t.Errorf("docker container: %+v", c)
	}
	if s := by["r-st"]; s.Kind != "storage" || !s.Up || s.DiskPct != 25 {
		t.Errorf("storage: %+v", s)
	}
	if d.Counts["vm"] != (Count{Total: 2, Up: 1}) || d.Counts["node"] != (Count{Total: 1, Up: 1}) {
		t.Errorf("counts: %+v", d.Counts)
	}
	if d.Resources[0].Kind != "node" {
		t.Errorf("nodes should sort first: %+v", d.Resources[0])
	}
	if len(d.Alerts) != 2 || d.Alerts[0].Level != "critical" || d.Alerts[0].Message != "windows is offline" {
		t.Errorf("alerts (critical first, summary preferred): %+v", d.Alerts)
	}
}

// Shape of older Pulse versions: separate arrays, Proxmox-style 0..1 CPU.
const stateLegacy = `{
 "nodes":[{"id":"pve-1","name":"pve1","status":"online","cpu":0.123,"memory":{"total":1000,"used":400},"disk":{"total":2000,"used":500},"uptime":3600}],
 "vms":[{"id":"q100","vmid":100,"name":"ubuntu","node":"pve1","type":"qemu","status":"running","cpu":0.5,"memory":{"total":4096,"used":1024}}],
 "containers":[{"id":"c200","vmid":200,"name":"docker","node":"pve1","type":"lxc","status":"stopped","cpu":0,"mem":10,"maxmem":20}]
}`

func TestParseLegacy(t *testing.T) {
	d := parse(t, stateLegacy)
	if d.Format != "legacy" || len(d.Resources) != 3 {
		t.Fatalf("legacy: %+v", d)
	}
	n, vm, ct := d.Resources[0], d.Resources[1], d.Resources[2]
	if n.Kind != "node" || n.CPU != 12.3 || n.MemPct != 40 || n.Parent != "" {
		t.Errorf("node: %+v", n)
	}
	if vm.Kind != "vm" || vm.CPU != 50 || vm.Parent != "pve1" {
		t.Errorf("vm: %+v", vm)
	}
	if ct.Kind != "lxc" || ct.Up || ct.MemPct != 50 {
		t.Errorf("ct (flat fields): %+v", ct)
	}
}

func TestClientSendsTokenAndDiagnoses(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-API-Token") != "secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Path != "/api/state" {
			t.Errorf("path %s", r.URL.Path)
		}
		_, _ = w.Write([]byte(stateResources))
	}))
	defer srv.Close()
	if _, err := New(srv.URL, "wrong", false).Get(context.Background()); err == nil {
		t.Fatal("expected auth error")
	}
	c := New(srv.URL+"/", "secret", false)
	d, err := c.Get(context.Background())
	if err != nil || len(d.Resources) != 7 || d.URL != srv.URL {
		t.Fatalf("get: %v %+v", err, d)
	}
	diag, err := c.Diagnose(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	types := diag["resourceTypes"].(map[string]int)
	if types["vm"] != 2 || diag["activeAlerts"].(int) != 2 {
		t.Errorf("diagnose: %+v", diag)
	}
}
