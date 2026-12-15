package api

// Network scan: when the admin asks (the Scan button in Detected apps, or
// an approved AI request), CasaDash looks for web pages on its own local
// network: private IPv4 addresses only, one /24 per network, a short list
// of web ports, one scan at a time and at most one a minute. What answers
// HTTP(S) shows up as detected apps. Results stay in memory only.

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/netip"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/robogrikis/casadash/internal/plugins"
)

// scanPorts are common ports of web interfaces.
var scanPorts = []int{80, 443, 81, 3000, 5000, 5001, 8000, 8080, 8081, 8443, 8888, 9000, 9090, 9443}

const (
	scanMaxNets    = 4
	scanWorkers    = 128
	scanDial       = 300 * time.Millisecond
	scanTimeLimit  = 90 * time.Second
	scanMinGap     = time.Minute
	scanMaxResults = 300
)

type lanFound struct {
	URL    string `json:"url"`
	Title  string `json:"title,omitempty"`
	Server string `json:"server,omitempty"`
}

type lanScan struct {
	mu       sync.Mutex
	running  bool
	started  time.Time
	finished time.Time
	nets     []string
	found    []lanFound
	err      string
}

// lanScanStatus is what the admin (and the AI) sees about the scan.
type lanScanStatus struct {
	Running  bool       `json:"running"`
	Started  *time.Time `json:"started,omitempty"`
	Finished *time.Time `json:"finished,omitempty"`
	Networks []string   `json:"networks,omitempty"`
	Found    int        `json:"found"`
	Error    string     `json:"error,omitempty"`
}

func (l *lanScan) status() lanScanStatus {
	l.mu.Lock()
	defer l.mu.Unlock()
	st := lanScanStatus{Running: l.running, Networks: l.nets, Found: len(l.found), Error: l.err}
	if !l.started.IsZero() {
		t := l.started
		st.Started = &t
	}
	if !l.finished.IsZero() {
		t := l.finished
		st.Finished = &t
	}
	return st
}

func (l *lanScan) results() []lanFound {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]lanFound(nil), l.found...)
}

// virtualIface: container and VM bridges, not the real network.
func virtualIface(name string) bool {
	for _, p := range []string{"docker", "br-", "veth", "virbr", "cni", "flannel", "cali", "vmnet", "vboxnet", "lxcbr", "podman"} {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

// ownNetworks lists the /24 networks of this machine's private IPv4 addresses.
func ownNetworks() []netip.Prefix {
	ifs, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []netip.Prefix
	for _, ifc := range ifs {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 || virtualIface(ifc.Name) {
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			n, ok := a.(*net.IPNet)
			if !ok || n.IP.To4() == nil {
				continue
			}
			ip, _ := netip.AddrFromSlice(n.IP.To4())
			if !ip.IsPrivate() {
				continue
			}
			ones, _ := n.Mask.Size()
			p, _ := ip.Prefix(max(ones, 24))
			if !containsPrefix(out, p) && len(out) < scanMaxNets {
				out = append(out, p)
			}
		}
	}
	return out
}

func containsPrefix(l []netip.Prefix, p netip.Prefix) bool {
	for _, x := range l {
		if x == p {
			return true
		}
	}
	return false
}

// parseScanNet checks a network the admin typed: private IPv4, /24 or smaller.
func parseScanNet(s string) (netip.Prefix, error) {
	s = strings.TrimSpace(s)
	if !strings.Contains(s, "/") {
		s += "/24"
	}
	p, err := netip.ParsePrefix(s)
	if err != nil || !p.Addr().Is4() {
		return netip.Prefix{}, fmt.Errorf("%q is not an IPv4 network such as 192.168.1.0/24", s)
	}
	if !p.Addr().IsPrivate() {
		return netip.Prefix{}, errors.New("only private networks (10.x, 172.16–31.x, 192.168.x) can be scanned")
	}
	if p.Bits() < 24 {
		return netip.Prefix{}, errors.New("scan at most a /24 (256 addresses) at a time")
	}
	return p.Masked(), nil
}

// startScan begins a scan in the background. network is optional.
func (s *Server) startScan(network string) (lanScanStatus, error) {
	var nets []netip.Prefix
	if network != "" {
		p, err := parseScanNet(network)
		if err != nil {
			return lanScanStatus{}, err
		}
		nets = []netip.Prefix{p}
	} else if nets = s.scanNets(); len(nets) == 0 {
		return lanScanStatus{}, errors.New("CasaDash found no private network of its own to scan. When it runs in Docker without host networking, type your network, e.g. 192.168.1.0/24")
	}
	l := &s.lan
	l.mu.Lock()
	if l.running {
		l.mu.Unlock()
		return lanScanStatus{}, errors.New("a scan is already running")
	}
	if since := time.Since(l.started); !l.started.IsZero() && since < scanMinGap {
		l.mu.Unlock()
		return lanScanStatus{}, fmt.Errorf("wait %d seconds before the next scan", int((scanMinGap-since).Seconds())+1)
	}
	l.running, l.started, l.finished, l.err = true, time.Now(), time.Time{}, ""
	l.nets = nil
	for _, n := range nets {
		l.nets = append(l.nets, n.String())
	}
	l.mu.Unlock()
	log.Printf("network scan: started (%d networks)", len(nets))
	go s.runScan(nets)
	return l.status(), nil
}

func (s *Server) runScan(nets []netip.Prefix) {
	ctx, cancel := context.WithTimeout(context.Background(), scanTimeLimit)
	defer cancel()
	found, err := scanNetworks(ctx, nets, s.scanDial, s.plugEng.SniffPage)
	l := &s.lan
	l.mu.Lock()
	defer l.mu.Unlock()
	l.running, l.finished, l.found = false, time.Now(), found
	if err != nil {
		l.err = err.Error()
	}
	log.Printf("network scan: done, %d web pages", len(found))
}

type dialFunc func(ctx context.Context, a netip.Addr, port int) bool

func tcpOpen(ctx context.Context, a netip.Addr, port int) bool {
	d := net.Dialer{Timeout: scanDial}
	c, err := d.DialContext(ctx, "tcp", netip.AddrPortFrom(a, uint16(port)).String())
	if err != nil {
		return false
	}
	c.Close()
	return true
}

// scanNetworks checks every address and port, then reads what answers.
func scanNetworks(ctx context.Context, nets []netip.Prefix, dial dialFunc, sniff func(context.Context, netip.Addr, int) (plugins.LANPage, bool)) ([]lanFound, error) {
	type target struct {
		a    netip.Addr
		port int
	}
	jobs := make(chan target)
	var mu sync.Mutex
	var open []target
	var wg sync.WaitGroup
	for range scanWorkers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for t := range jobs {
				if dial(ctx, t.a, t.port) {
					mu.Lock()
					open = append(open, t)
					mu.Unlock()
				}
			}
		}()
	}
feed:
	for _, n := range nets {
		for a := n.Addr(); n.Contains(a); a = a.Next() {
			if b := a.As4(); b[3] == 0 || b[3] == 255 {
				continue
			}
			for _, p := range scanPorts {
				select {
				case jobs <- target{a, p}:
				case <-ctx.Done():
					break feed
				}
			}
		}
	}
	close(jobs)
	wg.Wait()

	if len(open) > scanMaxResults {
		open = open[:scanMaxResults]
	}
	out := []lanFound{}
	sem := make(chan struct{}, 16)
	for _, t := range open {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			if pg, ok := sniff(ctx, t.a, t.port); ok {
				mu.Lock()
				out = append(out, lanFound{URL: cleanURL(pg.URL), Title: pg.Title, Server: pg.Server})
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	sort.Slice(out, func(i, j int) bool { return out[i].URL < out[j].URL })
	if ctx.Err() != nil {
		return out, errors.New("the scan took too long and stopped early; the results are partial")
	}
	return out, nil
}

// networkSuggestions turns scan results into detected apps, leaving out
// what is on the dashboard, offered by Docker already, or dismissed.
func (s *Server) networkSuggestions(ctx context.Context, onDash func(url, name string) bool, docker []suggestion) []suggestion {
	dismissed := s.dismissedDocker(ctx)
	seen := map[string]bool{}
	for _, d := range docker {
		seen[hostPort(d.URL)] = true
	}
	tiles, _ := s.store.Tiles(ctx)
	for _, t := range tiles {
		seen[hostPort(t.URL)] = true
	}
	out := []suggestion{}
	for _, f := range s.lan.results() {
		key := "lan|" + f.URL
		if seen[hostPort(f.URL)] || dismissed[key] || onDash(f.URL, "") {
			continue
		}
		name := f.Title
		if name == "" {
			name = strings.TrimPrefix(strings.TrimPrefix(f.URL, "http://"), "https://")
		}
		out = append(out, suggestion{Source: "network", Name: clip(name, 80), URL: f.URL, Description: f.Server, From: "network scan", Key: key})
	}
	return out
}

// cleanURL drops a default port and the trailing slash.
func cleanURL(u string) string {
	u = strings.TrimSuffix(u, "/")
	if strings.HasPrefix(u, "http://") {
		u = strings.TrimSuffix(u, ":80")
	} else if strings.HasPrefix(u, "https://") {
		u = strings.TrimSuffix(u, ":443")
	}
	return u
}

// hostPort is "host:port" of a link (default ports filled in), or "".
func hostPort(u string) string {
	u = strings.ToLower(strings.TrimSpace(u))
	def := "80"
	switch {
	case strings.HasPrefix(u, "https://"):
		u, def = u[8:], "443"
	case strings.HasPrefix(u, "http://"):
		u = u[7:]
	default:
		return ""
	}
	if i := strings.IndexAny(u, "/?#"); i >= 0 {
		u = u[:i]
	}
	if _, _, err := net.SplitHostPort(u); err != nil {
		u = net.JoinHostPort(strings.Trim(u, "[]"), def)
	}
	return u
}

// ---------- admin API ----------

func (s *Server) handleScanStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.lan.status())
}

func (s *Server) handleScanStart(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Network string `json:"network"`
	}
	_ = readJSON(r, &body)
	st, err := s.startScan(body.Network)
	if err != nil {
		httpErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, st)
}
