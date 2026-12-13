package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	socketio "github.com/PaienNate/pineutil/evsocket/v2"
	"github.com/gin-gonic/gin"

	"auth/api/h"
	"auth/internal/workspace/sshbox"
)

const (
	sshShellIDHeader  = "X-Pinecode-Ssh-Shell-Id"
	maxSFTPUploadSize = 512 << 20 // 512 MiB streaming SFTP upload ceiling
)

type sshWSControl struct {
	Type    string `json:"type"`
	Cols    int    `json:"cols,omitempty"`
	Rows    int    `json:"rows,omitempty"`
	Data    string `json:"data,omitempty"`
	Enabled *bool  `json:"enabled,omitempty"`
}

type sshWSServer struct {
	mgr     *sshbox.Manager
	sm      *socketio.SocketInstance
	handler http.HandlerFunc
}

func newSSHWSServer(mgr *sshbox.Manager) *sshWSServer {
	sm := socketio.NewSocketInstance()
	srv := &sshWSServer{
		mgr: mgr,
		sm:  sm,
	}
	sm.On(socketio.EventConnect, srv.onConnect)
	sm.On(socketio.EventDisconnect, srv.onDisconnect)
	sm.On(socketio.EventClose, srv.onDisconnect)
	srv.handler = sm.New()
	return srv
}

func (s *sshWSServer) Serve(ctx context.Context) error {
	<-ctx.Done()
	_ = s.sm.Shutdown()
	return ctx.Err()
}

func (s *sshWSServer) ginHandler(noAuth bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !h.AuthorizeWorkbenchGin(c, noAuth) {
			return
		}
		shellID := strings.TrimSpace(c.Param("id"))
		if shellID == "" || s.mgr == nil {
			c.AbortWithStatusJSON(http.StatusNotFound, gin.H{"message": "ssh shell not found"})
			return
		}
		if _, ok := s.mgr.GetShell(shellID); !ok {
			c.AbortWithStatusJSON(http.StatusNotFound, gin.H{"message": "ssh shell not found"})
			return
		}
		req := c.Request.Clone(c.Request.Context())
		req.Header = c.Request.Header.Clone()
		req.Header.Set(sshShellIDHeader, shellID)
		s.handler(c.Writer, req)
	}
}

func (s *sshWSServer) onConnect(payload *socketio.EventPayload) {
	kws := payload.Kws
	shellID := strings.TrimSpace(kws.GetRequestHeader(sshShellIDHeader))
	if shellID == "" || s.mgr == nil {
		kws.Close()
		return
	}
	sess, ok := s.mgr.GetShell(shellID)
	if !ok {
		s.emitJSON(kws, map[string]any{"type": "error", "message": "ssh shell not found"})
		kws.Close()
		return
	}

	history, events, unsub := sess.Subscribe()
	stopForward := make(chan struct{})
	var (
		closeOnce  sync.Once
		monMu      sync.Mutex
		monCancel  context.CancelFunc
		prevSample *sshbox.RawMetricsSample
	)
	stopMonitor := func() {
		monMu.Lock()
		if monCancel != nil {
			monCancel()
			monCancel = nil
		}
		monMu.Unlock()
	}
	startMonitor := func() {
		monMu.Lock()
		if monCancel != nil {
			monMu.Unlock()
			return
		}
		monCtx, cancel := context.WithCancel(context.Background())
		monCancel = cancel
		monMu.Unlock()

		go func() {
			defer cancel()
			ticker := time.NewTicker(2500 * time.Millisecond)
			defer ticker.Stop()
			sampleOnce := func() {
				if !kws.IsAlive() {
					return
				}
				sampleCtx, c := context.WithTimeout(monCtx, 6*time.Second)
				metrics, raw, err := s.mgr.SampleMetrics(sampleCtx, sess.HostID(), prevSample)
				c()
				if err != nil {
					return
				}
				cp := raw
				prevSample = &cp
				s.emitJSON(kws, map[string]any{
					"type": "metrics",
					"data": metrics,
				})
			}
			sampleOnce()
			for {
				select {
				case <-monCtx.Done():
					return
				case <-stopForward:
					return
				case <-ticker.C:
					sampleOnce()
				}
			}
		}()
	}

	cleanup := func() {
		closeOnce.Do(func() {
			stopMonitor()
			close(stopForward)
			unsub()
		})
	}
	kws.SetAttribute("cleanup", cleanup)

	kws.OnBinaryMessage = func(data []byte) {
		if len(data) > 0 {
			_, _ = sess.Write(data)
		}
	}
	kws.OnTextMessage = func(msg string) {
		var ctrl sshWSControl
		if err := json.Unmarshal([]byte(msg), &ctrl); err != nil {
			return
		}
		switch ctrl.Type {
		case "resize":
			_ = sess.Resize(ctrl.Cols, ctrl.Rows)
		case "input":
			if ctrl.Data != "" {
				_, _ = sess.Write([]byte(ctrl.Data))
			}
		case "ping":
			s.emitJSON(kws, map[string]any{"type": "pong"})
		case "monitor":
			if ctrl.Enabled != nil && *ctrl.Enabled {
				startMonitor()
			} else {
				stopMonitor()
			}
		}
	}

	snap := sess.Snapshot()
	s.emitJSON(kws, map[string]any{
		"type":     "ready",
		"id":       snap.ID,
		"hostId":   snap.HostID,
		"hostName": snap.HostName,
		"title":    snap.Title,
		"cwd":      snap.CWD,
		"cols":     snap.Cols,
		"rows":     snap.Rows,
		"status":   string(snap.Status),
		"exitCode": snap.ExitCode,
	})

	for _, chunk := range history {
		if len(chunk) == 0 {
			continue
		}
		if !kws.IsAlive() {
			cleanup()
			return
		}
		kws.Emit(chunk, socketio.BinaryMessage)
	}

	if snap.Status == sshbox.ShellExited || snap.Status == sshbox.ShellClosed {
		s.emitJSON(kws, map[string]any{"type": "exit", "code": snap.ExitCode})
	}

	go func() {
		defer cleanup()
		for {
			select {
			case <-stopForward:
				return
			case ev, open := <-events:
				if !open {
					return
				}
				switch ev.Kind {
				case sshbox.EventData:
					if len(ev.Data) > 0 {
						if !kws.IsAlive() {
							return
						}
						kws.Emit(ev.Data, socketio.BinaryMessage)
					}
				case sshbox.EventCWD:
					s.emitJSON(kws, map[string]any{"type": "cwd", "cwd": ev.CWD})
				case sshbox.EventExit:
					s.emitJSON(kws, map[string]any{"type": "exit", "code": ev.ExitCode})
				}
			}
		}
	}()
}

func (s *sshWSServer) onDisconnect(payload *socketio.EventPayload) {
	if raw := payload.Kws.GetAttribute("cleanup"); raw != nil {
		if cleanup, ok := raw.(func()); ok {
			cleanup()
		}
	}
}

func (s *sshWSServer) emitJSON(kws *socketio.WebsocketWrapper, msg map[string]any) {
	raw, err := json.Marshal(msg)
	if err != nil {
		return
	}
	if kws.IsAlive() {
		kws.Emit(raw, socketio.TextMessage)
	}
}

// sshSFTPDownloadHandler streams a remote file directly over HTTP without
// buffering the full payload in memory.
func sshSFTPDownloadHandler(mgr *sshbox.Manager, noAuth bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !h.AuthorizeWorkbenchGin(c, noAuth) {
			return
		}
		hostID := strings.TrimSpace(c.Param("id"))
		remotePath := strings.TrimSpace(c.Query("path"))
		if hostID == "" || remotePath == "" || mgr == nil {
			c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"message": "host id and path are required"})
			return
		}
		rc, filename, size, err := mgr.OpenDownload(c.Request.Context(), hostID, remotePath)
		if err != nil {
			c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"message": err.Error()})
			return
		}
		defer rc.Close()

		contentType := mime.TypeByExtension(path.Ext(filename))
		if contentType == "" {
			contentType = "application/octet-stream"
		}
		c.Header("Content-Type", contentType)
		c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
		if size >= 0 {
			c.Header("Content-Length", strconv.FormatInt(size, 10))
		}
		c.Status(http.StatusOK)
		_, _ = io.Copy(c.Writer, rc)
	}
}

// sshSFTPUploadHandler streams an uploaded file (either multipart/form-data
// field "file" or raw application/octet-stream body) directly to SFTP.
func sshSFTPUploadHandler(mgr *sshbox.Manager, noAuth bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !h.AuthorizeWorkbenchGin(c, noAuth) {
			return
		}
		hostID := strings.TrimSpace(c.Param("id"))
		targetPath := strings.TrimSpace(c.Query("path"))
		if hostID == "" || mgr == nil {
			c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"message": "host id is required"})
			return
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxSFTPUploadSize)

		ct := strings.ToLower(strings.TrimSpace(c.GetHeader("Content-Type")))
		if strings.HasPrefix(ct, "multipart/form-data") {
			mr, err := c.Request.MultipartReader()
			if err != nil {
				c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"message": "invalid multipart upload: " + err.Error()})
				return
			}
			var (
				totalBytes int64
				uploaded   []map[string]any
			)
			for {
				part, err := mr.NextPart()
				if err == io.EOF {
					break
				}
				if err != nil {
					c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"message": err.Error()})
					return
				}
				filename := strings.TrimSpace(part.FileName())
				if filename == "" {
					_ = part.Close()
					continue
				}
				dest := targetPath
				if dest == "" || strings.HasSuffix(dest, "/") {
					dest = path.Join(dest, path.Base(filename))
				}
				n, writeErr := mgr.WriteFile(c.Request.Context(), hostID, dest, part)
				_ = part.Close()
				if writeErr != nil {
					c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"message": writeErr.Error()})
					return
				}
				totalBytes += n
				uploaded = append(uploaded, map[string]any{
					"path":  dest,
					"bytes": n,
				})
			}
			if len(uploaded) == 0 {
				c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"message": "no file parts provided"})
				return
			}
			c.JSON(http.StatusOK, gin.H{"uploaded": uploaded, "bytes": totalBytes})
			return
		}

		if targetPath == "" {
			c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"message": "path query parameter is required"})
			return
		}
		n, err := mgr.WriteFile(c.Request.Context(), hostID, targetPath, c.Request.Body)
		if err != nil {
			c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"message": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"path": targetPath, "bytes": n})
	}
}
