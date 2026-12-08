// Package hoststats reads CPU, memory, network and disk usage from /proc (Linux).
// Inside a container, mount the host's /proc read-only and point ProcPath at it
// to see the host (LXC) numbers instead of the container's.
package hoststats

import (
	"bufio"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

type Stats struct {
	CPUPercent float64 `json:"cpuPercent"`
	CPUCores   int     `json:"cpuCores"`
	Load1      float64 `json:"load1"`
	MemTotal   uint64  `json:"memTotal"`
	MemUsed    uint64  `json:"memUsed"`
	DiskPath   string  `json:"diskPath"`
	DiskTotal  uint64  `json:"diskTotal"`
	DiskUsed   uint64  `json:"diskUsed"`
	NetRxRate  float64 `json:"netRxRate"` // bytes/s
	NetTxRate  float64 `json:"netTxRate"`
	Uptime     float64 `json:"uptime"`
	Hostname   string  `json:"hostname"`
}

type Collector struct {
	ProcPath string
	DiskPath string

	mu       sync.Mutex
	lastCPU  [2]uint64 // idle, total
	lastNet  [2]uint64 // rx, tx
	lastTime time.Time
}

func New(procPath, diskPath string) *Collector {
	if procPath == "" {
		procPath = "/proc"
	}
	if diskPath == "" {
		diskPath = "/"
	}
	c := &Collector{ProcPath: procPath, DiskPath: diskPath}
	c.Read() // prime deltas
	return c
}

// Read returns current stats. CPU and network rates are deltas since the previous call.
func (c *Collector) Read() Stats {
	c.mu.Lock()
	defer c.mu.Unlock()
	var s Stats
	now := time.Now()

	idle, total, cores := c.cpu()
	s.CPUCores = cores
	if c.lastCPU[1] > 0 && total > c.lastCPU[1] {
		dt := float64(total - c.lastCPU[1])
		di := float64(idle - c.lastCPU[0])
		s.CPUPercent = round1((1 - di/dt) * 100)
	}
	c.lastCPU = [2]uint64{idle, total}

	rx, tx := c.net()
	if !c.lastTime.IsZero() {
		secs := now.Sub(c.lastTime).Seconds()
		if secs > 0 && rx >= c.lastNet[0] && tx >= c.lastNet[1] {
			s.NetRxRate = round1(float64(rx-c.lastNet[0]) / secs)
			s.NetTxRate = round1(float64(tx-c.lastNet[1]) / secs)
		}
	}
	c.lastNet = [2]uint64{rx, tx}
	c.lastTime = now

	s.MemTotal, s.MemUsed = c.mem()
	s.Load1 = c.load()
	s.Uptime = c.uptime()

	s.DiskPath = c.DiskPath
	var fs syscall.Statfs_t
	if syscall.Statfs(c.DiskPath, &fs) == nil {
		s.DiskTotal = fs.Blocks * uint64(fs.Bsize)
		s.DiskUsed = (fs.Blocks - fs.Bfree) * uint64(fs.Bsize)
	}
	if b, err := os.ReadFile(filepath.Join(c.ProcPath, "sys/kernel/hostname")); err == nil {
		s.Hostname = strings.TrimSpace(string(b))
	}
	return s
}

func (c *Collector) cpu() (idle, total uint64, cores int) {
	f, err := os.Open(filepath.Join(c.ProcPath, "stat"))
	if err != nil {
		return
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "cpu ") {
			fields := strings.Fields(line)[1:]
			for i, v := range fields {
				n, _ := strconv.ParseUint(v, 10, 64)
				if i < 8 { // user..steal; guest is already counted in user
					total += n
				}
				if i == 3 || i == 4 { // idle + iowait
					idle += n
				}
			}
		} else if strings.HasPrefix(line, "cpu") {
			cores++
		}
	}
	return
}

func (c *Collector) mem() (total, used uint64) {
	f, err := os.Open(filepath.Join(c.ProcPath, "meminfo"))
	if err != nil {
		return
	}
	defer f.Close()
	vals := map[string]uint64{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) >= 2 {
			n, _ := strconv.ParseUint(fields[1], 10, 64)
			vals[strings.TrimSuffix(fields[0], ":")] = n * 1024
		}
	}
	total = vals["MemTotal"]
	if avail, ok := vals["MemAvailable"]; ok && avail <= total {
		used = total - avail
	}
	return
}

func (c *Collector) net() (rx, tx uint64) {
	f, err := os.Open(filepath.Join(c.ProcPath, "net/dev"))
	if err != nil {
		return
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		name, rest, ok := strings.Cut(sc.Text(), ":")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		if name == "lo" || strings.HasPrefix(name, "veth") || strings.HasPrefix(name, "docker") || strings.HasPrefix(name, "br-") {
			continue
		}
		fields := strings.Fields(rest)
		if len(fields) >= 9 {
			r, _ := strconv.ParseUint(fields[0], 10, 64)
			t, _ := strconv.ParseUint(fields[8], 10, 64)
			rx += r
			tx += t
		}
	}
	return
}

func (c *Collector) load() float64 {
	b, err := os.ReadFile(filepath.Join(c.ProcPath, "loadavg"))
	if err != nil {
		return 0
	}
	f := strings.Fields(string(b))
	if len(f) == 0 {
		return 0
	}
	v, _ := strconv.ParseFloat(f[0], 64)
	return v
}

func (c *Collector) uptime() float64 {
	b, err := os.ReadFile(filepath.Join(c.ProcPath, "uptime"))
	if err != nil {
		return 0
	}
	f := strings.Fields(string(b))
	if len(f) == 0 {
		return 0
	}
	v, _ := strconv.ParseFloat(f[0], 64)
	return v
}

func round1(v float64) float64 { return float64(int64(v*10+0.5)) / 10 }
