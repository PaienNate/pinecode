// Package sysmon collects lightweight host, Go runtime, process, and storage
// telemetry into an in-memory ring buffer for the live server dashboard.
package sysmon

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/disk"
	"github.com/shirou/gopsutil/v4/host"
	"github.com/shirou/gopsutil/v4/load"
	"github.com/shirou/gopsutil/v4/mem"
	"github.com/shirou/gopsutil/v4/process"
)

const (
	defaultHistoryCapacity = 90
	defaultTickInterval    = 2 * time.Second
	minFastSampleGap       = 800 * time.Millisecond
	slowRefreshInterval    = 20 * time.Second
)

// Config controls paths and sampling behavior for a Monitor.
type Config struct {
	StartedAt       time.Time
	DataDir         string
	DBPath          string
	LogDir          string
	HistoryCapacity int
	TickInterval    time.Duration
}

// HostMetrics describes the host machine's current utilization and specs.
type HostMetrics struct {
	Hostname     string
	OS           string
	Platform     string
	Arch         string
	CPUModel     string
	CPUCores     int
	CPUThreads   int
	CPUPercent   float64
	Load1        float64
	Load5        float64
	Load15       float64
	MemTotal     uint64
	MemUsed      uint64
	MemAvailable uint64
	MemPercent   float64
	SwapTotal    uint64
	SwapUsed     uint64
	SwapPercent  float64
	DiskPath     string
	DiskTotal    uint64
	DiskUsed     uint64
	DiskFree     uint64
	DiskPercent  float64
	UptimeSec    uint64
}

// ProcessMetrics describes the current PineCode process and Go runtime.
type ProcessMetrics struct {
	PID           int32
	GoVersion     string
	UptimeSec     int64
	CPUPercent    float64
	RSSBytes      uint64
	HeapAlloc     uint64
	HeapInuse     uint64
	HeapSys       uint64
	StackInuse    uint64
	SysBytes      uint64
	Goroutines    int
	NumGC         uint32
	LastGCPauseNS uint64
	NextGC        uint64
}

// StorageMetrics reports sizes of PineCode's local SQLite database and logs.
type StorageMetrics struct {
	DBPath   string
	DBBytes  int64
	LogDir   string
	LogBytes int64
}

// Sample is one point stored in the in-memory ring buffer.
type Sample struct {
	Timestamp      int64
	HostCPUPercent float64
	HostMemPercent float64
	ProcCPUPercent float64
	ProcRSSBytes   uint64
	HeapAlloc      uint64
	HeapInuse      uint64
	Goroutines     int
	LastGCPauseMS  float64
}

// Snapshot is a point-in-time telemetry view plus recent ring-buffer history.
type Snapshot struct {
	Timestamp int64
	Host      HostMetrics
	Process   ProcessMetrics
	Storage   StorageMetrics
	History   []Sample
}

// GCResult captures memory stats before and after an explicit GC + FreeOSMemory.
type GCResult struct {
	HeapBefore uint64
	HeapAfter  uint64
	RSSBefore  uint64
	RSSAfter   uint64
	DurationMS float64
}

// Monitor keeps a fixed-size in-memory history of host and runtime metrics.
type Monitor struct {
	cfg      Config
	proc     *process.Process
	static   staticHostInfo
	mu       sync.Mutex
	lastFast time.Time
	lastSlow time.Time
	slowDisk diskCache
	slowStor StorageMetrics
	latest   Snapshot
	ring     []Sample
	ringHead int
	ringLen  int
	started  bool
}

type staticHostInfo struct {
	hostname   string
	osName     string
	platform   string
	arch       string
	cpuModel   string
	cpuCores   int
	cpuThreads int
	pid        int32
	goVersion  string
}

type diskCache struct {
	path    string
	total   uint64
	used    uint64
	free    uint64
	percent float64
}

// New constructs a Monitor with tiered caching and an in-memory ring buffer.
func New(cfg Config) *Monitor {
	if cfg.StartedAt.IsZero() {
		cfg.StartedAt = time.Now()
	}
	if strings.TrimSpace(cfg.DataDir) == "" {
		cfg.DataDir = "./data"
	}
	if strings.TrimSpace(cfg.DBPath) == "" {
		cfg.DBPath = "./data/auth.db"
	}
	if strings.TrimSpace(cfg.LogDir) == "" {
		cfg.LogDir = "./data/logs"
	}
	if cfg.HistoryCapacity <= 0 {
		cfg.HistoryCapacity = defaultHistoryCapacity
	}
	if cfg.TickInterval <= 0 {
		cfg.TickInterval = defaultTickInterval
	}

	pid := int32(os.Getpid()) // #nosec G115 -- OS PID fits in int32 on all supported platforms
	proc, _ := process.NewProcess(pid)

	m := &Monitor{
		cfg:    cfg,
		proc:   proc,
		static: collectStaticHostInfo(pid),
		ring:   make([]Sample, cfg.HistoryCapacity),
	}
	// Prime baseline CPU deltas so the very first user-visible sample is meaningful.
	_, _ = cpu.Percent(0, false)
	if proc != nil {
		_, _ = proc.Percent(0)
	}
	m.sampleLocked(time.Now(), true)
	return m
}

// Run executes the background ring-buffer sampler until ctx is canceled.
// It satisfies suture.Service-style blocking loops.
func (m *Monitor) Run(ctx context.Context) error {
	if m == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ticker := time.NewTicker(m.cfg.TickInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case now := <-ticker.C:
			m.mu.Lock()
			if now.Sub(m.lastFast) >= minFastSampleGap {
				m.sampleLocked(now, false)
			}
			m.mu.Unlock()
		}
	}
}

// Start launches the lightweight background ring-buffer sampler in a goroutine
// until ctx ends. Calling Start more than once is a no-op.
func (m *Monitor) Start(ctx context.Context) {
	if m == nil {
		return
	}
	m.mu.Lock()
	if m.started {
		m.mu.Unlock()
		return
	}
	m.started = true
	m.mu.Unlock()

	go func() { _ = m.Run(ctx) }()
}

// Snapshot returns the latest metrics and the full ring-buffer history.
// When the previous sample is older than minFastSampleGap, a fresh sample is
// taken immediately so 1s dashboard polling sees real-time changes.
func (m *Monitor) Snapshot() Snapshot {
	m.mu.Lock()
	defer m.mu.Unlock()

	now := time.Now()
	if m.ringLen == 0 || now.Sub(m.lastFast) >= minFastSampleGap {
		m.sampleLocked(now, false)
	}
	out := m.latest
	out.History = m.copyHistoryLocked()
	return out
}

// TriggerGC runs Go garbage collection and releases unused memory back to the OS,
// then records a fresh sample and returns before/after heap and RSS sizes.
func (m *Monitor) TriggerGC() GCResult {
	var beforeMem runtime.MemStats
	runtime.ReadMemStats(&beforeMem)
	beforeRSS := m.readRSS()

	start := time.Now()
	runtime.GC()
	debug.FreeOSMemory()
	elapsed := time.Since(start)

	var afterMem runtime.MemStats
	runtime.ReadMemStats(&afterMem)
	afterRSS := m.readRSS()

	m.mu.Lock()
	m.sampleLocked(time.Now(), false)
	m.mu.Unlock()

	return GCResult{
		HeapBefore: beforeMem.HeapAlloc,
		HeapAfter:  afterMem.HeapAlloc,
		RSSBefore:  beforeRSS,
		RSSAfter:   afterRSS,
		DurationMS: float64(elapsed.Microseconds()) / 1000.0,
	}
}

func (m *Monitor) readRSS() uint64 {
	if m.proc == nil {
		return 0
	}
	if mi, err := m.proc.MemoryInfo(); err == nil && mi != nil {
		return mi.RSS
	}
	return 0
}

func (m *Monitor) sampleLocked(now time.Time, forceSlow bool) {
	if forceSlow || m.lastSlow.IsZero() || now.Sub(m.lastSlow) >= slowRefreshInterval {
		m.slowDisk = collectDisk(m.cfg.DataDir)
		m.slowStor = collectStorage(m.cfg.DBPath, m.cfg.LogDir)
		m.lastSlow = now
	}

	var hostCPUPct float64
	if pcts, err := cpu.Percent(0, false); err == nil && len(pcts) > 0 {
		hostCPUPct = clampPercent(pcts[0])
	}

	var load1, load5, load15 float64
	if avg, err := load.Avg(); err == nil && avg != nil {
		load1, load5, load15 = avg.Load1, avg.Load5, avg.Load15
	}

	var memTotal, memUsed, memAvail uint64
	var memPct float64
	if vm, err := mem.VirtualMemory(); err == nil && vm != nil {
		memTotal = vm.Total
		memUsed = vm.Used
		memAvail = vm.Available
		memPct = clampPercent(vm.UsedPercent)
	}

	var swapTotal, swapUsed uint64
	var swapPct float64
	if sw, err := mem.SwapMemory(); err == nil && sw != nil {
		swapTotal = sw.Total
		swapUsed = sw.Used
		swapPct = clampPercent(sw.UsedPercent)
	}

	hostUptime, _ := host.Uptime()

	var procCPUPct float64
	var rss uint64
	if m.proc != nil {
		if p, err := m.proc.Percent(0); err == nil && p >= 0 {
			procCPUPct = p
		}
		if mi, err := m.proc.MemoryInfo(); err == nil && mi != nil {
			rss = mi.RSS
		}
	}

	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	goroutines := runtime.NumGoroutine()
	var lastPauseNS uint64
	if ms.NumGC > 0 {
		lastPauseNS = ms.PauseNs[(ms.NumGC+255)%256]
	}

	ts := now.UnixMilli()
	procUptime := int64(now.Sub(m.cfg.StartedAt).Seconds())
	if procUptime < 0 {
		procUptime = 0
	}

	m.latest = Snapshot{
		Timestamp: ts,
		Host: HostMetrics{
			Hostname:     m.static.hostname,
			OS:           m.static.osName,
			Platform:     m.static.platform,
			Arch:         m.static.arch,
			CPUModel:     m.static.cpuModel,
			CPUCores:     m.static.cpuCores,
			CPUThreads:   m.static.cpuThreads,
			CPUPercent:   hostCPUPct,
			Load1:        load1,
			Load5:        load5,
			Load15:       load15,
			MemTotal:     memTotal,
			MemUsed:      memUsed,
			MemAvailable: memAvail,
			MemPercent:   memPct,
			SwapTotal:    swapTotal,
			SwapUsed:     swapUsed,
			SwapPercent:  swapPct,
			DiskPath:     m.slowDisk.path,
			DiskTotal:    m.slowDisk.total,
			DiskUsed:     m.slowDisk.used,
			DiskFree:     m.slowDisk.free,
			DiskPercent:  m.slowDisk.percent,
			UptimeSec:    hostUptime,
		},
		Process: ProcessMetrics{
			PID:           m.static.pid,
			GoVersion:     m.static.goVersion,
			UptimeSec:     procUptime,
			CPUPercent:    procCPUPct,
			RSSBytes:      rss,
			HeapAlloc:     ms.HeapAlloc,
			HeapInuse:     ms.HeapInuse,
			HeapSys:       ms.HeapSys,
			StackInuse:    ms.StackInuse,
			SysBytes:      ms.Sys,
			Goroutines:    goroutines,
			NumGC:         ms.NumGC,
			LastGCPauseNS: lastPauseNS,
			NextGC:        ms.NextGC,
		},
		Storage: m.slowStor,
	}

	sample := Sample{
		Timestamp:      ts,
		HostCPUPercent: hostCPUPct,
		HostMemPercent: memPct,
		ProcCPUPercent: procCPUPct,
		ProcRSSBytes:   rss,
		HeapAlloc:      ms.HeapAlloc,
		HeapInuse:      ms.HeapInuse,
		Goroutines:     goroutines,
		LastGCPauseMS:  float64(lastPauseNS) / 1e6,
	}
	m.pushSampleLocked(sample)
	m.lastFast = now
}

func (m *Monitor) pushSampleLocked(s Sample) {
	if len(m.ring) == 0 {
		return
	}
	m.ring[m.ringHead] = s
	m.ringHead = (m.ringHead + 1) % len(m.ring)
	if m.ringLen < len(m.ring) {
		m.ringLen++
	}
}

func (m *Monitor) copyHistoryLocked() []Sample {
	if m.ringLen == 0 {
		return []Sample{}
	}
	out := make([]Sample, m.ringLen)
	start := (m.ringHead - m.ringLen + len(m.ring)) % len(m.ring)
	for i := range m.ringLen {
		out[i] = m.ring[(start+i)%len(m.ring)]
	}
	return out
}

func collectStaticHostInfo(pid int32) staticHostInfo {
	info := staticHostInfo{
		osName:     runtime.GOOS,
		arch:       runtime.GOARCH,
		cpuThreads: runtime.NumCPU(),
		cpuCores:   runtime.NumCPU(),
		pid:        pid,
		goVersion:  runtime.Version(),
	}
	if hn, err := os.Hostname(); err == nil {
		info.hostname = hn
	}
	if hi, err := host.Info(); err == nil && hi != nil {
		if hi.Hostname != "" {
			info.hostname = hi.Hostname
		}
		if hi.Platform != "" {
			if hi.PlatformVersion != "" {
				info.platform = hi.Platform + " " + hi.PlatformVersion
			} else {
				info.platform = hi.Platform
			}
		}
	}
	if physical, err := cpu.Counts(false); err == nil && physical > 0 {
		info.cpuCores = physical
	}
	if logical, err := cpu.Counts(true); err == nil && logical > 0 {
		info.cpuThreads = logical
	}
	if infos, err := cpu.Info(); err == nil && len(infos) > 0 {
		info.cpuModel = strings.TrimSpace(infos[0].ModelName)
	}
	return info
}

func collectDisk(dataDir string) diskCache {
	target := dataDir
	if abs, err := filepath.Abs(target); err == nil {
		target = abs
	}
	// If dataDir doesn't exist yet, fall back to its parent or current dir.
	for candidate := target; candidate != ""; {
		if _, err := os.Stat(candidate); err == nil { // #nosec G703 -- configured data directory
			target = candidate
			break
		}
		parent := filepath.Dir(candidate)
		if parent == candidate {
			break
		}
		candidate = parent
	}
	usage, err := disk.Usage(target)
	if err != nil || usage == nil {
		return diskCache{path: target}
	}
	return diskCache{
		path:    target,
		total:   usage.Total,
		used:    usage.Used,
		free:    usage.Free,
		percent: clampPercent(usage.UsedPercent),
	}
}

func collectStorage(dbPath, logDir string) StorageMetrics {
	stor := StorageMetrics{
		DBPath: dbPath,
		LogDir: logDir,
	}
	if abs, err := filepath.Abs(dbPath); err == nil {
		stor.DBPath = abs
	}
	if abs, err := filepath.Abs(logDir); err == nil {
		stor.LogDir = abs
	}
	// Count SQLite main file plus WAL/SHM sidecars if present.
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if info, err := os.Stat(stor.DBPath + suffix); err == nil && !info.IsDir() { // #nosec G703 -- configured SQLite path
			stor.DBBytes += info.Size()
		}
	}
	if info, err := os.Stat(stor.LogDir); err == nil && info.IsDir() { // #nosec G703 -- configured log directory
		_ = filepath.WalkDir(stor.LogDir, func(_ string, entry fs.DirEntry, walkErr error) error {
			if walkErr == nil && !entry.IsDir() {
				if fi, fiErr := entry.Info(); fiErr == nil {
					stor.LogBytes += fi.Size()
				}
			}
			return nil
		})
	}
	return stor
}

func clampPercent(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}
