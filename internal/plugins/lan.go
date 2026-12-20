package plugins

// LAN access for native plugins: CasaDash searches the local network on a
// plugin's behalf. The plugin never gets a socket; it asks for one of three
// operations and CasaDash does the work under these rules:
//
//   - only native plugins whose manifest declares "permissions": {"lan": true},
//     and only after the admin granted it (RunOpts.LAN);
//   - only private addresses (10/8, 172.16/12, 192.168/16, fc00::/7);
//   - scan and sniff only reach an address the user typed into one of the
//     widget's text or url settings, or one that answered a DDP search for
//     this widget;
//   - bounded: at most lanCallsPerRun operations and maxScanPorts connects
//     per run, scanWorkers at a time, short timeouts, and every operation
//     ends inside the run's own 30 s limit.
//
// Operations (request {"op", "host", "from", "to", "ports"}):
//
//	ddp    Sony's device discovery protocol (PS5: UDP 9302). host empty
//	       broadcasts; otherwise it asks that one address.
//	scan   TCP connect to ports (or from..to) of host; returns open ports.
//	sniff  HTTP GET / on ports of host; returns status, <title>, Server.

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	lanCallsPerRun = 8
	maxScanPorts   = 9000 // connects per run
	scanWorkers    = 200
	dialTimeout    = 300 * time.Millisecond
	scanCap        = 18 * time.Second
	maxSniffPorts  = 32
	sniffTimeout   = 2 * time.Second
	sniffBody      = 64 << 10
	ddpWait        = 1500 * time.Millisecond
	ddpMaxDevices  = 16
	// DDPPort is where PS5 consoles answer DDP searches (PS4: 987).
	DDPPort = 9302
)

// ddpSearch asks every console that listens to say who it is.
const ddpSearch = "SRCH * HTTP/1.1\ndevice-discovery-protocol-version:00030010\n"

// RunOpts are the per-widget parts of a run, carried in its context.
type RunOpts struct {
	Widget string          // widget id; "" for a test run
	State  json.RawMessage // what the plugin returned as state last time
	LAN    bool            // the admin granted this plugin LAN access
	// Dismissed: keys of suggestions the admin turned down
	Dismissed []string
}

type runOptsKey struct{}

// WithRun attaches a widget's run options to a context.
func WithRun(ctx context.Context, o RunOpts) context.Context {
	return context.WithValue(ctx, runOptsKey{}, o)
}

func runOpts(ctx context.Context) RunOpts {
	o, _ := ctx.Value(runOptsKey{}).(RunOpts)
	return o
}

type lanReq struct {
	Op    string `json:"op"`
	Host  string `json:"host"`
	From  int    `json:"from"`
	To    int    `json:"to"`
	Ports []int  `json:"ports"`
}

// LANDevice is one answer to a DDP search.
type LANDevice struct {
	IP     string            `json:"ip"`
	Status int               `json:"status"`
	Fields map[string]string `json:"fields,omitempty"`
}

// LANPage is a port that answered HTTP.
type LANPage struct {
	Port   int    `json:"port"`
	URL    string `json:"url"`
	Status int    `json:"status"`
	Title  string `json:"title,omitempty"`
	Server string `json:"server,omitempty"`
}

type lanResp struct {
	Devices []LANDevice `json:"devices,omitempty"`
	Open    []int       `json:"open,omitempty"`
	Partial bool        `json:"partial,omitempty"`
	Pages   []LANPage   `json:"pages,omitempty"`
	Error   string      `json:"error,omitempty"`
}

// lanCall is the LAN side of one native run.
type lanCall struct {
	e        *Engine
	widget   string
	settings map[string]any
	m        *Manifest
	mu       sync.Mutex
	calls    int
	connects int
}

// isPrivate is the default address rule: private ranges only, never
// loopback, link-local, multicast or public addresses.
func isPrivate(a netip.Addr) bool { return a.Unmap().IsPrivate() }

func (e *Engine) lanOK(a netip.Addr) bool {
	if e.lanAddrOK != nil {
		return e.lanAddrOK(a)
	}
	return isPrivate(a)
}

func (e *Engine) ddpTarget() int {
	if e.ddpPort != 0 {
		return e.ddpPort
	}
	return DDPPort
}

func (c *lanCall) do(ctx context.Context, raw []byte) lanResp {
	if !c.m.Native || !c.m.Permissions.LAN {
		return lanResp{Error: "this plugin may not use the local network (its manifest does not ask for it)"}
	}
	if !runOpts(ctx).LAN {
		return lanResp{Error: "LAN access is not granted: allow it in Settings → Plugins and connections"}
	}
	var r lanReq
	if err := json.Unmarshal(raw, &r); err != nil {
		return lanResp{Error: "LAN request is not valid JSON"}
	}
	c.mu.Lock()
	c.calls++
	n := c.calls
	c.mu.Unlock()
	if n > lanCallsPerRun {
		return lanResp{Error: fmt.Sprintf("more than %d LAN operations in one run", lanCallsPerRun)}
	}
	switch r.Op {
	case "ddp":
		return c.ddp(ctx, r.Host)
	case "scan", "sniff":
		addr, err := c.target(r.Host)
		if err != nil {
			return lanResp{Error: err.Error()}
		}
		ports, err := portList(r)
		if err != nil {
			return lanResp{Error: err.Error()}
		}
		if r.Op == "scan" {
			return c.scan(ctx, addr, ports)
		}
		if len(ports) > maxSniffPorts {
			return lanResp{Error: fmt.Sprintf("sniff takes at most %d ports", maxSniffPorts)}
		}
		return c.sniff(ctx, addr, ports)
	}
	return lanResp{Error: "unknown LAN operation"}
}

// typed reports whether the user typed this address into a text or url
// setting of the widget.
func (c *lanCall) typed(a netip.Addr) bool {
	for _, f := range c.m.Settings {
		if f.Type != "text" && f.Type != "url" {
			continue
		}
		s, _ := c.settings[f.Key].(string)
		s = strings.TrimSpace(s)
		if u, err := url.Parse(s); err == nil && u.Hostname() != "" {
			s = u.Hostname()
		}
		if b, err := netip.ParseAddr(s); err == nil && b.Unmap() == a.Unmap() {
			return true
		}
	}
	return false
}

// target checks the address of a scan or sniff.
func (c *lanCall) target(host string) (netip.Addr, error) {
	a, err := netip.ParseAddr(strings.TrimSpace(host))
	if err != nil {
		return netip.Addr{}, errors.New("LAN: give an IP address")
	}
	a = a.Unmap()
	if !c.e.lanOK(a) {
		return netip.Addr{}, errors.New("LAN: only private addresses (192.168.x.x, 10.x.x.x, 172.16–31.x.x)")
	}
	if !c.typed(a) && !c.e.ddpSeen(c.widget, a) {
		return netip.Addr{}, errors.New("LAN: this address was neither set in the widget nor found by a search")
	}
	return a, nil
}

func portList(r lanReq) ([]int, error) {
	var ports []int
	switch {
	case len(r.Ports) > 0 && (r.From != 0 || r.To != 0):
		return nil, errors.New("LAN: give ports or from/to, not both")
	case len(r.Ports) > 0:
		if len(r.Ports) > maxScanPorts {
			return nil, fmt.Errorf("LAN: at most %d ports", maxScanPorts)
		}
		ports = append(ports, r.Ports...)
	default:
		if r.From < 1 || r.To > 65535 || r.From > r.To {
			return nil, errors.New("LAN: ports must be between 1 and 65535")
		}
		if r.To-r.From+1 > maxScanPorts {
			return nil, fmt.Errorf("LAN: at most %d ports", maxScanPorts)
		}
		for p := r.From; p <= r.To; p++ {
			ports = append(ports, p)
		}
	}
	seen := map[int]bool{}
	out := ports[:0]
	for _, p := range ports {
		if p < 1 || p > 65535 {
			return nil, errors.New("LAN: ports must be between 1 and 65535")
		}
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	return out, nil
}

// ---- ddp ----

func (c *lanCall) ddp(ctx context.Context, host string) lanResp {
	dst := netip.AddrFrom4([4]byte{255, 255, 255, 255})
	unicast := strings.TrimSpace(host) != ""
	if unicast {
		a, err := netip.ParseAddr(strings.TrimSpace(host))
		if err != nil || !c.e.lanOK(a.Unmap()) || !c.typed(a.Unmap()) {
			return lanResp{Error: "LAN: a DDP search goes to everyone, or to an address set in the widget"}
		}
		dst = a.Unmap()
	}
	network := "udp4"
	if dst.Is6() {
		network = "udp6"
	}
	conn, err := net.ListenUDP(network, nil)
	if err != nil {
		return lanResp{Error: "DDP: " + err.Error()}
	}
	defer conn.Close()
	deadline := time.Now().Add(ddpWait)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = conn.SetDeadline(deadline)
	targets := []netip.Addr{dst}
	if !unicast {
		// some networks drop 255.255.255.255: also each LAN's own broadcast
		targets = append(targets, subnetBroadcasts()...)
	}
	sent := 0
	var sendErr error
	for _, t := range targets {
		to := net.UDPAddrFromAddrPort(netip.AddrPortFrom(t, uint16(c.e.ddpTarget())))
		for range 2 { // UDP may drop a packet: ask twice
			if _, err := conn.WriteToUDP([]byte(ddpSearch), to); err != nil {
				sendErr = err
				continue
			}
			sent++
		}
	}
	if sent == 0 {
		return lanResp{Error: "DDP: " + sendErr.Error()}
	}
	found := map[netip.Addr]LANDevice{}
	buf := make([]byte, 2048)
	for len(found) < ddpMaxDevices {
		n, from, err := conn.ReadFromUDPAddrPort(buf)
		if err != nil {
			break // deadline
		}
		a := from.Addr().Unmap()
		if !c.e.lanOK(a) || (unicast && a != dst) {
			continue
		}
		d, ok := parseDDP(buf[:n])
		if !ok {
			continue
		}
		d.IP = a.String()
		found[a] = d
		if unicast {
			break
		}
	}
	out := lanResp{Devices: []LANDevice{}}
	for a, d := range found {
		c.e.rememberDDP(c.widget, a)
		out.Devices = append(out.Devices, d)
	}
	sort.Slice(out.Devices, func(i, j int) bool { return out.Devices[i].IP < out.Devices[j].IP })
	return out
}

// subnetBroadcasts lists the broadcast addresses of this machine's private
// IPv4 networks, e.g. 192.168.1.255.
func subnetBroadcasts() []netip.Addr {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	var out []netip.Addr
	for _, a := range addrs {
		n, ok := a.(*net.IPNet)
		if !ok {
			continue
		}
		ip4, mask := n.IP.To4(), n.Mask
		if ip4 == nil || len(mask) != net.IPv4len {
			continue
		}
		ip, _ := netip.AddrFromSlice(ip4)
		if !ip.IsPrivate() {
			continue
		}
		var b [4]byte
		for i := range b {
			b[i] = ip4[i] | ^mask[i]
		}
		if bc := netip.AddrFrom4(b); bc != ip && len(out) < 8 {
			out = append(out, bc)
		}
	}
	return out
}

// parseDDP reads a reply: "HTTP/1.1 200 Ok" then "key:value" lines.
func parseDDP(b []byte) (LANDevice, bool) {
	lines := strings.Split(strings.ReplaceAll(string(b), "\r", ""), "\n")
	f := strings.Fields(lines[0])
	if len(f) < 2 || !strings.HasPrefix(f[0], "HTTP/") {
		return LANDevice{}, false
	}
	status, err := strconv.Atoi(f[1])
	if err != nil {
		return LANDevice{}, false
	}
	d := LANDevice{Status: status, Fields: map[string]string{}}
	for _, l := range lines[1:] {
		k, v, ok := strings.Cut(l, ":")
		k = strings.TrimSpace(k)
		if !ok || k == "" || len(d.Fields) >= 32 {
			continue
		}
		d.Fields[clip(k, 40)] = clip(strings.TrimSpace(v), 120)
	}
	return d, true
}

// ddpSeen and rememberDDP keep, per widget, the addresses that answered a
// DDP search, so later runs may scan them.
func (e *Engine) ddpSeen(widget string, a netip.Addr) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.ddp[widget][a]
}

func (e *Engine) rememberDDP(widget string, a netip.Addr) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.ddp == nil {
		e.ddp = map[string]map[netip.Addr]bool{}
	}
	if e.ddp[widget] == nil {
		e.ddp[widget] = map[netip.Addr]bool{}
	}
	if len(e.ddp[widget]) < ddpMaxDevices {
		e.ddp[widget][a] = true
	}
}

// ---- scan ----

func (c *lanCall) scan(ctx context.Context, a netip.Addr, ports []int) lanResp {
	c.mu.Lock()
	if c.connects+len(ports) > maxScanPorts {
		c.mu.Unlock()
		return lanResp{Error: fmt.Sprintf("LAN: more than %d port checks in one run", maxScanPorts)}
	}
	c.connects += len(ports)
	c.mu.Unlock()

	ctx, cancel := context.WithTimeout(ctx, scanCap)
	defer cancel()
	jobs := make(chan int)
	var (
		mu   sync.Mutex
		open []int
		wg   sync.WaitGroup
	)
	d := net.Dialer{Timeout: dialTimeout}
	for range min(scanWorkers, len(ports)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for p := range jobs {
				conn, err := d.DialContext(ctx, "tcp", netip.AddrPortFrom(a, uint16(p)).String())
				if err == nil {
					conn.Close()
					mu.Lock()
					open = append(open, p)
					mu.Unlock()
				}
			}
		}()
	}
	partial := false
feed:
	for _, p := range ports {
		select {
		case jobs <- p:
		case <-ctx.Done():
			partial = true
			break feed
		}
	}
	close(jobs)
	wg.Wait()
	if ctx.Err() != nil {
		partial = true
	}
	sort.Ints(open)
	if open == nil {
		open = []int{}
	}
	return lanResp{Open: open, Partial: partial}
}

// ---- sniff ----

func (c *lanCall) sniff(ctx context.Context, a netip.Addr, ports []int) lanResp {
	var (
		mu    sync.Mutex
		pages = []LANPage{}
		wg    sync.WaitGroup
	)
	for _, p := range ports {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if pg, ok := c.e.sniffPort(ctx, a, p); ok {
				mu.Lock()
				pages = append(pages, pg)
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	sort.Slice(pages, func(i, j int) bool { return pages[i].Port < pages[j].Port })
	return lanResp{Pages: pages}
}

// sniffPort tries http, then https (self-signed certificates are fine:
// only the title is read), and never follows redirects.
func (e *Engine) sniffPort(ctx context.Context, a netip.Addr, port int) (LANPage, bool) {
	hp := netip.AddrPortFrom(a, uint16(port)).String()
	for _, scheme := range []string{"http", "https"} {
		u := scheme + "://" + hp + "/"
		tr := &http.Transport{
			DialContext:           (&net.Dialer{Timeout: sniffTimeout}).DialContext,
			TLSClientConfig:       &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // only reads a page title on the LAN
			ResponseHeaderTimeout: sniffTimeout,
			DisableKeepAlives:     true,
		}
		client := &http.Client{Transport: tr, Timeout: sniffTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return LANPage{}, false
		}
		req.Header.Set("User-Agent", e.UserAgent)
		resp, err := client.Do(req)
		if err != nil {
			tr.CloseIdleConnections()
			continue
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, sniffBody))
		resp.Body.Close()
		tr.CloseIdleConnections()
		return LANPage{Port: port, URL: u, Status: resp.StatusCode, Title: pageTitle(body),
			Server: clip(resp.Header.Get("Server"), 60)}, true
	}
	return LANPage{}, false
}

// SniffPage reads what answers HTTP(S) at a LAN address and port: its
// address and page title (for the admin's network scan).
func (e *Engine) SniffPage(ctx context.Context, a netip.Addr, port int) (LANPage, bool) {
	return e.sniffPort(ctx, a, port)
}

// pageTitle returns the text of the first <title>, unescaped and tidied.
func pageTitle(b []byte) string {
	low := bytes.ToLower(b)
	i := bytes.Index(low, []byte("<title"))
	if i < 0 {
		return ""
	}
	j := bytes.IndexByte(low[i:], '>')
	if j < 0 {
		return ""
	}
	start := i + j + 1
	end := bytes.Index(low[start:], []byte("</title"))
	if end < 0 {
		return ""
	}
	t := html.UnescapeString(string(b[start : start+end]))
	return clip(strings.Join(strings.Fields(t), " "), 80)
}
