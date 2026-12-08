// Package pulse reads monitoring data from a Pulse (rcourtman/Pulse) instance.
//
// Current Pulse serves GET /api/state as a "StateFrontend": a unified `resources` list
// (nodes, VMs, LXCs, Docker hosts/containers, agents, storage, PBS, ...) plus
// `activeAlerts`. Older Pulse versions served separate `nodes`/`vms`/`containers`
// arrays; those are still understood. Parsing is tolerant because the exact units and
// type names aren't documented: anything missing simply doesn't show.
package pulse

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

// Resource is one thing Pulse monitors.
type Resource struct {
	ID        string  `json:"id"`
	Type      string  `json:"type"` // as reported by Pulse: node, vm, system-container, docker-host, ...
	Kind      string  `json:"kind"` // normalized: node | vm | lxc | docker-host | docker | host | storage | pbs | other
	Name      string  `json:"name"`
	Parent    string  `json:"parent,omitempty"`
	Status    string  `json:"status"`
	Up        bool    `json:"up"`
	CPU       float64 `json:"cpu"` // percent, -1 = unknown
	MemPct    float64 `json:"memPct"`
	MemUsed   float64 `json:"memUsed"`
	MemTotal  float64 `json:"memTotal"`
	DiskPct   float64 `json:"diskPct"`
	DiskUsed  float64 `json:"diskUsed"`
	DiskTotal float64 `json:"diskTotal"`
	Uptime    float64 `json:"uptime"`
	Incidents int     `json:"incidents,omitempty"`
}

type Alert struct {
	ID       string `json:"id"`
	Level    string `json:"level"` // warning | critical
	Resource string `json:"resource"`
	Message  string `json:"message"`
	Since    string `json:"since,omitempty"`
}

type Count struct {
	Total int `json:"total"`
	Up    int `json:"up"`
}

type Data struct {
	Resources []Resource       `json:"resources"`
	Alerts    []Alert          `json:"alerts"`
	Counts    map[string]Count `json:"counts"` // by Kind
	Format    string           `json:"format"` // "resources" (current Pulse) or "legacy"
	Fetched   time.Time        `json:"fetched"`
	URL       string           `json:"url"`
}

type Client struct {
	BaseURL string
	Token   string
	http    *http.Client

	mu     sync.Mutex
	cache  *Data
	raw    map[string]any
	cached time.Time
}

func New(baseURL, token string, insecure bool) *Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	if insecure {
		tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} //nolint:gosec
	}
	return &Client{
		BaseURL: strings.TrimRight(baseURL, "/"),
		Token:   token,
		http:    &http.Client{Transport: tr, Timeout: 10 * time.Second},
	}
}

// Get returns cached data if younger than 5s.
func (c *Client) Get(ctx context.Context) (*Data, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cache != nil && time.Since(c.cached) < 5*time.Second {
		return c.cache, nil
	}
	var raw map[string]any
	if err := c.getJSON(ctx, "/api/state", &raw); err != nil {
		return nil, err
	}
	d := Parse(raw)
	d.Fetched = time.Now()
	d.URL = c.BaseURL
	c.cache, c.raw, c.cached = d, raw, time.Now()
	return d, nil
}

// Diagnose summarizes the raw /api/state response (keys, type names, one sample per type)
// so parsing can be checked against a real instance. No secrets are in that response.
func (c *Client) Diagnose(ctx context.Context) (map[string]any, error) {
	if _, err := c.Get(ctx); err != nil {
		return nil, err
	}
	c.mu.Lock()
	raw := c.raw
	c.mu.Unlock()
	keys := make([]string, 0, len(raw))
	for k := range raw {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := map[string]any{"topLevelKeys": keys}
	samples := map[string]any{}
	types := map[string]int{}
	for _, r := range list(raw, "resources") {
		t := str(r, "type")
		types[t]++
		if _, ok := samples[t]; !ok {
			samples[t] = trimSample(r)
		}
	}
	out["resourceTypes"] = types
	out["resourceSamples"] = samples
	for _, k := range []string{"nodes", "vms", "containers", "dockerHosts", "hosts"} {
		if l := list(raw, k); len(l) > 0 {
			out["legacy_"+k] = map[string]any{"count": len(l), "sample": trimSample(l[0])}
		}
	}
	if a := list(raw, "activeAlerts"); len(a) > 0 {
		out["alertSample"] = trimSample(a[0])
	}
	out["activeAlerts"] = len(list(raw, "activeAlerts"))
	return out, nil
}

// trimSample keeps scalar fields and small nested metric objects; drops big blobs.
func trimSample(m map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range m {
		switch vv := v.(type) {
		case string, float64, bool, nil:
			out[k] = vv
		case map[string]any:
			if len(vv) <= 8 {
				out[k] = vv
			} else {
				out[k] = fmt.Sprintf("{object, %d keys}", len(vv))
			}
		case []any:
			out[k] = fmt.Sprintf("[array, %d items]", len(vv))
		}
	}
	return out
}

func (c *Client) getJSON(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+path, nil)
	if err != nil {
		return err
	}
	if c.Token != "" {
		req.Header.Set("X-API-Token", c.Token)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
		hint := ""
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			hint = " (check the API token and that it has the monitoring:read scope)"
		}
		return fmt.Errorf("pulse %s: HTTP %d%s: %s", path, resp.StatusCode, hint, strings.TrimSpace(string(b)))
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 64<<20)).Decode(out)
}

// ignored reports resource types that are not things that run: Docker
// images, networks and volumes. Counting them made "Containers" show
// hundreds when a host has a few dozen.
func ignored(typ string) bool {
	switch strings.ToLower(typ) {
	case "docker-image", "docker-network", "docker-volume", "image", "network", "volume":
		return true
	}
	return false
}

// Parse converts a Pulse /api/state document into Data.
func Parse(raw map[string]any) *Data {
	d := &Data{Resources: []Resource{}, Alerts: []Alert{}, Counts: map[string]Count{}}
	if res := list(raw, "resources"); len(res) > 0 {
		d.Format = "resources"
		byID := map[string]string{}
		for _, r := range res {
			byID[str(r, "id")] = firstNonEmpty(str(r, "displayName"), str(r, "name"))
		}
		for _, r := range res {
			if !ignored(str(r, "type")) {
				d.Resources = append(d.Resources, fromResource(r, byID))
			}
		}
	} else {
		d.Format = "legacy"
		d.Resources = append(d.Resources, legacy(raw)...)
	}
	normalizeCPU(d.Resources)

	for _, a := range list(raw, "activeAlerts") {
		d.Alerts = append(d.Alerts, Alert{
			ID:       str(a, "id"),
			Level:    strings.ToLower(str(a, "level")),
			Resource: firstNonEmpty(str(a, "resourceName"), str(a, "resourceId")),
			Message:  firstNonEmpty(str(a, "summary"), str(a, "message")),
			Since:    str(a, "startTime"),
		})
	}
	sort.SliceStable(d.Alerts, func(i, j int) bool {
		return d.Alerts[i].Level == "critical" && d.Alerts[j].Level != "critical"
	})

	for _, r := range d.Resources {
		c := d.Counts[r.Kind]
		c.Total++
		if r.Up {
			c.Up++
		}
		d.Counts[r.Kind] = c
	}
	sort.SliceStable(d.Resources, func(i, j int) bool {
		a, b := d.Resources[i], d.Resources[j]
		if kindOrder(a.Kind) != kindOrder(b.Kind) {
			return kindOrder(a.Kind) < kindOrder(b.Kind)
		}
		if a.Up != b.Up {
			return a.Up
		}
		return strings.ToLower(a.Name) < strings.ToLower(b.Name)
	})
	return d
}

func fromResource(r map[string]any, byID map[string]string) Resource {
	typ := str(r, "type")
	res := Resource{
		ID:        str(r, "id"),
		Type:      typ,
		Kind:      kindOf(typ, str(r, "technology"), str(r, "platformType")),
		Name:      firstNonEmpty(str(r, "displayName"), str(r, "name"), str(r, "id")),
		Parent:    firstNonEmpty(str(r, "parentName"), byID[str(r, "parentId")]),
		Status:    strings.ToLower(str(r, "status")),
		CPU:       -1,
		Uptime:    num(r, "uptime"),
		Incidents: int(num(r, "incidentCount")),
	}
	if m, ok := r["cpu"].(map[string]any); ok {
		res.CPU = num(m, "current")
	} else if v, ok := r["cpu"].(float64); ok {
		res.CPU = v
	}
	res.MemPct, res.MemUsed, res.MemTotal = metric(r["memory"])
	res.DiskPct, res.DiskUsed, res.DiskTotal = metric(r["disk"])
	res.Up = isUp(res.Status)
	return res
}

// metric reads a ResourceMetricFrontend {current, used, total}: percent from used/total
// when both are present, else `current` (assumed percent).
func metric(v any) (pct, used, total float64) {
	m, ok := v.(map[string]any)
	if !ok {
		return 0, 0, 0
	}
	used, total = num(m, "used"), num(m, "total")
	if total > 0 {
		pct = used / total * 100
	} else {
		pct = num(m, "current", "usage")
		if pct > 0 && pct <= 1 {
			pct *= 100
		}
	}
	return round1(pct), used, total
}

func legacy(raw map[string]any) []Resource {
	var out []Resource
	add := func(key, defKind string) {
		for _, g := range list(raw, key) {
			kind := defKind
			switch strings.ToLower(str(g, "type")) {
			case "qemu", "vm":
				kind = "vm"
			case "lxc":
				kind = "lxc"
			}
			r := Resource{
				ID:     str(g, "id"),
				Type:   str(g, "type"),
				Kind:   kind,
				Name:   firstNonEmpty(str(g, "name"), str(g, "node"), str(g, "host")),
				Parent: str(g, "node"),
				Status: strings.ToLower(str(g, "status", "connectionHealth")),
				CPU:    num(g, "cpu"),
				Uptime: num(g, "uptime"),
			}
			if kind == "node" {
				r.Parent = ""
			}
			r.MemUsed, r.MemTotal = sub(g, "memory", "used", "mem"), sub(g, "memory", "total", "maxmem")
			r.DiskUsed, r.DiskTotal = sub(g, "disk", "used", "disk"), sub(g, "disk", "total", "maxdisk")
			if r.MemTotal > 0 {
				r.MemPct = round1(r.MemUsed / r.MemTotal * 100)
			}
			if r.DiskTotal > 0 {
				r.DiskPct = round1(r.DiskUsed / r.DiskTotal * 100)
			}
			r.Up = isUp(r.Status)
			out = append(out, r)
		}
	}
	add("nodes", "node")
	add("vms", "vm")
	add("containers", "lxc")
	return out
}

// normalizeCPU: Proxmox-style values are 0..1 fractions. If no value exceeds 1, scale them.
func normalizeCPU(rs []Resource) {
	frac := false
	for _, r := range rs {
		if r.CPU > 1.0001 {
			return
		}
		if r.CPU > 0 {
			frac = true
		}
	}
	if !frac {
		return
	}
	for i := range rs {
		if rs[i].CPU > 0 {
			rs[i].CPU = round1(rs[i].CPU * 100)
		}
	}
}

func kindOf(typ, tech, platform string) string {
	t := strings.ToLower(typ + " " + tech)
	switch {
	case strings.Contains(t, "docker") && (strings.Contains(t, "host") || strings.Contains(t, "runtime")):
		return "docker-host"
	case strings.Contains(t, "docker") || strings.Contains(t, "app-container") || strings.Contains(t, "podman"):
		return "docker"
	case typ == "node" || strings.Contains(t, "hypervisor"):
		return "node"
	case typ == "vm" || strings.Contains(t, "qemu") || strings.Contains(t, "virtual-machine"):
		return "vm"
	case strings.Contains(t, "system-container") || strings.Contains(t, "lxc"):
		return "lxc"
	case strings.Contains(t, "storage") || strings.Contains(t, "datastore") || strings.Contains(t, "pool"):
		return "storage"
	case strings.Contains(t, "pbs") || strings.Contains(t, "backup"):
		return "pbs"
	case strings.Contains(t, "host") || strings.Contains(t, "agent"):
		return "host"
	}
	if strings.EqualFold(platform, "docker") {
		return "docker"
	}
	return "other"
}

func kindOrder(k string) int {
	for i, v := range []string{"node", "host", "docker-host", "pbs", "vm", "lxc", "docker", "storage", "other"} {
		if v == k {
			return i
		}
	}
	return 99
}

func isUp(status string) bool {
	switch status {
	case "running", "online", "up", "healthy", "connected", "active", "available", "ok":
		return true
	}
	return strings.HasPrefix(status, "up ") || strings.HasPrefix(status, "running")
}

func list(m map[string]any, key string) []map[string]any {
	arr, _ := m[key].([]any)
	out := make([]map[string]any, 0, len(arr))
	for _, v := range arr {
		if mm, ok := v.(map[string]any); ok {
			out = append(out, mm)
		}
	}
	return out
}

func str(m map[string]any, keys ...string) string {
	for _, k := range keys {
		switch v := m[k].(type) {
		case string:
			if v != "" {
				return v
			}
		case float64:
			return fmt.Sprintf("%g", v)
		}
	}
	return ""
}

func num(m map[string]any, keys ...string) float64 {
	for _, k := range keys {
		if v, ok := m[k].(float64); ok {
			return v
		}
	}
	return 0
}

// sub reads obj[key][field] when obj[key] is an object, else a flat key (Proxmox-style).
func sub(m map[string]any, key, field, flat string) float64 {
	if o, ok := m[key].(map[string]any); ok {
		return num(o, field)
	}
	return num(m, flat)
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

func round1(v float64) float64 { return float64(int64(v*10+0.5)) / 10 }
