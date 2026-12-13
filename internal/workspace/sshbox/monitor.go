package sshbox

import (
	"context"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
)

// remoteMonitorCmd is a single read-only POSIX/Linux command that gathers host
// telemetry and top processes over an existing SSH session without installing
// any remote agent. Forces LC_ALL=C / LANG=C for deterministic ASCII parsing.
const remoteMonitorCmd = `sh -c '
export LANG=C LANGUAGE=C LC_ALL=C
printf "===HOST===\n"; hostname 2>/dev/null || true
printf "===OS===\n"; uname -srm 2>/dev/null || true
printf "===UPTIME===\n"; cat /proc/uptime 2>/dev/null || true
printf "===LOAD===\n"; cat /proc/loadavg 2>/dev/null || uptime 2>/dev/null || true
printf "===CPU===\n"; head -n 1 /proc/stat 2>/dev/null || true
printf "===CORES===\n"; nproc 2>/dev/null || grep -c ^processor /proc/cpuinfo 2>/dev/null || sysctl -n hw.ncpu 2>/dev/null || echo 1
printf "===MEM===\n"; cat /proc/meminfo 2>/dev/null || true
printf "===DISK===\n"; df -kP / 2>/dev/null | tail -n 1 || true
printf "===NET===\n"; cat /proc/net/dev 2>/dev/null || true
printf "===PROC===\n"; (ps -eo pid=,user:24=,pcpu=,pmem=,rss=,args= --sort=-pcpu 2>/dev/null || ps -eo pid=,user=,pcpu=,pmem=,rss=,args= 2>/dev/null) | head -n 40 || true
'`

// SampleMetrics probes remote host RTT latency, CPU, memory, swap, disk, load,
// uptime, network counters, and top processes over the pooled SSH connection.
func (m *Manager) SampleMetrics(ctx context.Context, hostID string, prev *RawMetricsSample) (Metrics, RawMetricsSample, error) {
	// Measure pure SSH channel round-trip latency via keepalive ping first.
	var latencyMS int64
	if pc, _, connErr := m.acquireConn(ctx, hostID); connErr == nil && pc.client != nil {
		pingStart := time.Now()
		if _, _, err := pc.client.SendRequest("keepalive@openssh.com", true, nil); err == nil {
			elapsed := time.Since(pingStart)
			latencyMS = elapsed.Milliseconds()
			if latencyMS == 0 && elapsed > 0 {
				latencyMS = 1
			}
		}
	}

	execStart := time.Now()
	res, err := m.Exec(ctx, hostID, remoteMonitorCmd, "", 8*time.Second)
	if err != nil {
		return Metrics{}, RawMetricsSample{}, err
	}
	if latencyMS == 0 {
		latencyMS = maxInt64(1, time.Since(execStart).Milliseconds())
	}
	metrics, raw := ParseMonitorOutput(res.Stdout, time.Now().UnixMilli(), prev)
	metrics.LatencyMS = latencyMS
	return metrics, raw, nil
}

// ParseMonitorOutput parses the structured output of remoteMonitorCmd into a
// Metrics snapshot and monotonic RawMetricsSample for delta calculations.
func ParseMonitorOutput(output string, nowMS int64, prev *RawMetricsSample) (Metrics, RawMetricsSample) {
	sections := splitMonitorSections(output)
	m := Metrics{
		Timestamp: nowMS,
		Hostname:  firstLine(sections["HOST"]),
		OS:        firstLine(sections["OS"]),
		DiskMount: "/",
	}
	raw := RawMetricsSample{
		SampledAt: nowMS,
		Valid:     true,
	}

	// Uptime
	if fields := strings.Fields(sections["UPTIME"]); len(fields) >= 1 {
		if sec, err := strconv.ParseFloat(fields[0], 64); err == nil && sec >= 0 {
			m.UptimeSec = int64(sec)
		}
	}

	// Load average
	if fields := strings.Fields(sections["LOAD"]); len(fields) >= 3 {
		if l1, err := strconv.ParseFloat(fields[0], 64); err == nil {
			m.Load1 = l1
			if l5, err5 := strconv.ParseFloat(fields[1], 64); err5 == nil {
				m.Load5 = l5
			}
			if l15, err15 := strconv.ParseFloat(fields[2], 64); err15 == nil {
				m.Load15 = l15
			}
		} else if idx := strings.Index(sections["LOAD"], "load average:"); idx >= 0 {
			tail := strings.ReplaceAll(sections["LOAD"][idx+len("load average:"):], ",", " ")
			lf := strings.Fields(tail)
			if len(lf) >= 3 {
				m.Load1, _ = strconv.ParseFloat(lf[0], 64)
				m.Load5, _ = strconv.ParseFloat(lf[1], 64)
				m.Load15, _ = strconv.ParseFloat(lf[2], 64)
			}
		}
	}

	// CPU cores
	if cores, err := strconv.Atoi(firstLine(sections["CORES"])); err == nil && cores > 0 {
		m.CPUCores = cores
	}

	// CPU jiffies from /proc/stat ("cpu  user nice system idle iowait irq softirq steal ...")
	if fields := strings.Fields(sections["CPU"]); len(fields) >= 5 && fields[0] == "cpu" {
		var total, idle uint64
		for i := 1; i < len(fields); i++ {
			v, err := strconv.ParseUint(fields[i], 10, 64)
			if err != nil {
				continue
			}
			total += v
			if i == 4 || i == 5 { // idle + iowait
				idle += v
			}
		}
		raw.CPUTotal = total
		raw.CPUIdle = idle
		if prev != nil && prev.Valid && raw.CPUTotal > prev.CPUTotal {
			dTotal := raw.CPUTotal - prev.CPUTotal
			var dIdle uint64
			if raw.CPUIdle >= prev.CPUIdle {
				dIdle = raw.CPUIdle - prev.CPUIdle
			}
			if dTotal > 0 {
				busy := float64(dTotal-minUint64(dTotal, dIdle)) / float64(dTotal) * 100.0
				m.CPUPercent = math.Round(busy*10) / 10
			}
		}
	}

	// Memory & Swap from /proc/meminfo (values in kB)
	var memTotal, memAvail, memFree, buffers, cached, swapTotal, swapFree int64
	hasMemAvail := false
	for _, line := range strings.Split(sections["MEM"], "\n") {
		parts := strings.SplitN(line, ":", 2)
		if len(parts) != 2 {
			continue
		}
		key := strings.TrimSpace(parts[0])
		vf := strings.Fields(parts[1])
		if len(vf) == 0 {
			continue
		}
		valKB, err := strconv.ParseInt(vf[0], 10, 64)
		if err != nil {
			continue
		}
		valBytes := valKB * 1024
		switch key {
		case "MemTotal":
			memTotal = valBytes
		case "MemAvailable":
			memAvail = valBytes
			hasMemAvail = true
		case "MemFree":
			memFree = valBytes
		case "Buffers":
			buffers = valBytes
		case "Cached":
			cached = valBytes
		case "SwapTotal":
			swapTotal = valBytes
		case "SwapFree":
			swapFree = valBytes
		}
	}
	if memTotal > 0 {
		m.MemTotalBytes = memTotal
		if hasMemAvail {
			m.MemUsedBytes = maxInt64(0, memTotal-memAvail)
		} else {
			m.MemUsedBytes = maxInt64(0, memTotal-memFree-buffers-cached)
		}
	}
	if swapTotal > 0 {
		m.SwapTotalBytes = swapTotal
		m.SwapUsedBytes = maxInt64(0, swapTotal-swapFree)
	}

	// Root disk from `df -kP /` ("Filesystem 1024-blocks Used Available Capacity Mounted on")
	if fields := strings.Fields(sections["DISK"]); len(fields) >= 6 {
		if totalKB, err := strconv.ParseInt(fields[1], 10, 64); err == nil && totalKB > 0 {
			m.DiskTotalBytes = totalKB * 1024
		}
		if usedKB, err := strconv.ParseInt(fields[2], 10, 64); err == nil && usedKB >= 0 {
			m.DiskUsedBytes = usedKB * 1024
		}
		m.DiskMount = fields[5]
	}

	// Network throughput from /proc/net/dev (excluding loopback `lo`)
	var rxTotal, txTotal uint64
	for _, line := range strings.Split(sections["NET"], "\n") {
		idx := strings.IndexByte(line, ':')
		if idx <= 0 {
			continue
		}
		iface := strings.TrimSpace(line[:idx])
		if iface == "" || iface == "lo" {
			continue
		}
		fields := strings.Fields(line[idx+1:])
		if len(fields) < 9 {
			continue
		}
		rx, err1 := strconv.ParseUint(fields[0], 10, 64)
		tx, err2 := strconv.ParseUint(fields[8], 10, 64)
		if err1 == nil {
			rxTotal += rx
		}
		if err2 == nil {
			txTotal += tx
		}
	}
	raw.NetRx = rxTotal
	raw.NetTx = txTotal
	if prev != nil && prev.Valid && nowMS > prev.SampledAt {
		dtSec := float64(nowMS-prev.SampledAt) / 1000.0
		if dtSec > 0 {
			if raw.NetRx >= prev.NetRx {
				m.NetRxBytesPerSec = math.Round(float64(raw.NetRx-prev.NetRx) / dtSec)
			}
			if raw.NetTx >= prev.NetTx {
				m.NetTxBytesPerSec = math.Round(float64(raw.NetTx-prev.NetTx) / dtSec)
			}
		}
	}

	m.Processes = parseProcessList(sections["PROC"])
	return m, raw
}

func parseProcessList(section string) []ProcessInfo {
	if strings.TrimSpace(section) == "" {
		return []ProcessInfo{}
	}
	lines := strings.Split(section, "\n")
	out := make([]ProcessInfo, 0, len(lines))
	for _, rawLine := range lines {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 6 {
			continue
		}
		pid, err := strconv.Atoi(fields[0])
		if err != nil || pid <= 0 {
			continue
		}
		user := fields[1]
		cpuPct, err1 := strconv.ParseFloat(fields[2], 64)
		memPct, err2 := strconv.ParseFloat(fields[3], 64)
		rssKB, err3 := strconv.ParseInt(fields[4], 10, 64)
		if err1 != nil || err2 != nil || err3 != nil {
			continue
		}
		cmd := strings.Join(fields[5:], " ")
		// Skip the transient monitor probe subshell itself so the list stays clean.
		if strings.Contains(cmd, "===PROC===") || strings.HasPrefix(cmd, "ps -eo pid=") {
			continue
		}
		if len(cmd) > 240 {
			cmd = cmd[:240] + "..."
		}
		out = append(out, ProcessInfo{
			PID:        pid,
			User:       user,
			CPUPercent: math.Round(cpuPct*10) / 10,
			MemPercent: math.Round(memPct*10) / 10,
			RSSBytes:   maxInt64(0, rssKB) * 1024,
			Command:    cmd,
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].CPUPercent != out[j].CPUPercent {
			return out[i].CPUPercent > out[j].CPUPercent
		}
		return out[i].RSSBytes > out[j].RSSBytes
	})
	if len(out) > 25 {
		out = out[:25]
	}
	return out
}

func splitMonitorSections(output string) map[string]string {
	sections := make(map[string]string)
	var curKey string
	var buf strings.Builder
	flush := func() {
		if curKey != "" {
			sections[curKey] = strings.TrimSpace(buf.String())
		}
		buf.Reset()
	}
	for _, line := range strings.Split(output, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "===") && strings.HasSuffix(trimmed, "===") && len(trimmed) > 6 {
			flush()
			curKey = trimmed[3 : len(trimmed)-3]
			continue
		}
		if curKey != "" {
			buf.WriteString(line)
			buf.WriteByte('\n')
		}
	}
	flush()
	return sections
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if idx := strings.IndexByte(s, '\n'); idx >= 0 {
		return strings.TrimSpace(s[:idx])
	}
	return s
}

func minUint64(a, b uint64) uint64 {
	if a < b {
		return a
	}
	return b
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}
