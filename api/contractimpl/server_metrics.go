package contractimpl

import (
	"bytes"
	"context"
	"runtime"
	"runtime/pprof"
	"time"

	"auth/api/contract"
	"auth/internal/host/sysmon"
	"auth/internal/workspace/mcp"
	"auth/model"
)

func (d Deps) sysmonMonitor() *sysmon.Monitor {
	if d.Sysmon != nil {
		return d.Sysmon
	}
	return sysmon.New(sysmon.Config{StartedAt: d.StartedAt})
}

func (d Deps) serverMetrics(ctx context.Context) (any, error) {
	snap := d.sysmonMonitor().Snapshot()

	var sqliteHealth *contract.ServerSQLiteHealth
	if db, err := d.db(); err == nil && db != nil {
		rep := model.ProbeDBHealth(ctx, db, snap.Storage.DBPath)
		sqliteHealth = &contract.ServerSQLiteHealth{
			OK:               rep.OK,
			WriteLockMs:      rep.WriteLockMs,
			DBBytes:          rep.DBBytes,
			WALBytes:         rep.WALBytes,
			SHMBytes:         rep.SHMBytes,
			FreelistPages:    rep.FreelistPages,
			PageSize:         rep.PageSize,
			OpenConnections:  rep.OpenConnections,
			InUseConnections: rep.InUseConnections,
			PoolWaitCount:    rep.PoolWaitCount,
			PoolWaitMs:       rep.PoolWaitMs,
			Error:            rep.Error,
		}
	}

	activeSessions, runningShells, activeWorkers := d.Runs.runtimeCounts()

	var mcpTotal, mcpConnected int
	if pool := d.mcpPool(); pool != nil {
		servers := pool.Servers(d.Directory)
		mcpTotal = len(servers)
		for _, srv := range servers {
			if srv.Status.Status == mcp.StatusConnected {
				mcpConnected++
			}
		}
	}

	var lspTotal, lspRunning int
	if pool := d.lspPool(); pool != nil {
		statuses := pool.Status(d.Directory)
		lspTotal = len(statuses)
		for _, st := range statuses {
			if st.Running {
				lspRunning++
			}
		}
	}

	history := make([]contract.ServerMetricSample, 0, len(snap.History))
	for _, sample := range snap.History {
		history = append(history, contract.ServerMetricSample{
			Timestamp:      sample.Timestamp,
			HostCPUPercent: sample.HostCPUPercent,
			HostMemPercent: sample.HostMemPercent,
			ProcCPUPercent: sample.ProcCPUPercent,
			ProcRSSBytes:   sample.ProcRSSBytes,
			HeapAlloc:      sample.HeapAlloc,
			HeapInuse:      sample.HeapInuse,
			Goroutines:     sample.Goroutines,
			LastGCPauseMS:  sample.LastGCPauseMS,
		})
	}

	return &contract.ServerMetricsResponse{
		Body: contract.ServerMetrics{
			Timestamp: snap.Timestamp,
			Host: contract.ServerHostMetrics{
				Hostname:     snap.Host.Hostname,
				OS:           snap.Host.OS,
				Platform:     snap.Host.Platform,
				Arch:         snap.Host.Arch,
				CPUModel:     snap.Host.CPUModel,
				CPUCores:     snap.Host.CPUCores,
				CPUThreads:   snap.Host.CPUThreads,
				CPUPercent:   snap.Host.CPUPercent,
				Load1:        snap.Host.Load1,
				Load5:        snap.Host.Load5,
				Load15:       snap.Host.Load15,
				MemTotal:     snap.Host.MemTotal,
				MemUsed:      snap.Host.MemUsed,
				MemAvailable: snap.Host.MemAvailable,
				MemPercent:   snap.Host.MemPercent,
				SwapTotal:    snap.Host.SwapTotal,
				SwapUsed:     snap.Host.SwapUsed,
				SwapPercent:  snap.Host.SwapPercent,
				DiskPath:     snap.Host.DiskPath,
				DiskTotal:    snap.Host.DiskTotal,
				DiskUsed:     snap.Host.DiskUsed,
				DiskFree:     snap.Host.DiskFree,
				DiskPercent:  snap.Host.DiskPercent,
				UptimeSec:    snap.Host.UptimeSec,
			},
			Process: contract.ServerProcessMetrics{
				PID:           snap.Process.PID,
				GoVersion:     snap.Process.GoVersion,
				UptimeSec:     snap.Process.UptimeSec,
				CPUPercent:    snap.Process.CPUPercent,
				RSSBytes:      snap.Process.RSSBytes,
				HeapAlloc:     snap.Process.HeapAlloc,
				HeapInuse:     snap.Process.HeapInuse,
				HeapSys:       snap.Process.HeapSys,
				StackInuse:    snap.Process.StackInuse,
				SysBytes:      snap.Process.SysBytes,
				Goroutines:    snap.Process.Goroutines,
				NumGC:         snap.Process.NumGC,
				LastGCPauseNS: snap.Process.LastGCPauseNS,
				NextGC:        snap.Process.NextGC,
			},
			Storage: contract.ServerStorageMetrics{
				DBPath:   snap.Storage.DBPath,
				DBBytes:  snap.Storage.DBBytes,
				LogDir:   snap.Storage.LogDir,
				LogBytes: snap.Storage.LogBytes,
			},
			SQLite: sqliteHealth,
			Runtime: contract.ServerRuntimeMetrics{
				ActiveSessions: activeSessions,
				SSEClients:     contract.SubscriberCount(),
				RunningShells:  runningShells,
				MCPTotal:       mcpTotal,
				MCPConnected:   mcpConnected,
				LSPTotal:       lspTotal,
				LSPRunning:     lspRunning,
				Workers:        activeWorkers,
			},
			History: history,
		},
	}, nil
}

func (d Deps) serverGC() (any, error) {
	res := d.sysmonMonitor().TriggerGC()
	return &contract.ServerGCResponse{
		Body: contract.ServerGCResult{
			HeapBefore: res.HeapBefore,
			HeapAfter:  res.HeapAfter,
			RSSBefore:  res.RSSBefore,
			RSSAfter:   res.RSSAfter,
			DurationMS: res.DurationMS,
		},
	}, nil
}

func (d Deps) serverGoroutines() (any, error) {
	var buf bytes.Buffer
	if prof := pprof.Lookup("goroutine"); prof != nil {
		_ = prof.WriteTo(&buf, 1)
	}
	return &contract.ServerGoroutinesResponse{
		Body: contract.ServerGoroutines{
			Count:      runtime.NumGoroutine(),
			CapturedAt: time.Now().UnixMilli(),
			Dump:       buf.String(),
		},
	}, nil
}
