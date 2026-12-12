package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"

	socketio "github.com/PaienNate/pineutil/evsocket/v2"
	"github.com/gin-gonic/gin"

	"auth/api/h"
	"auth/internal/workspace/terminal"
)

const terminalIDHeader = "X-Pinecode-Terminal-Id"

type terminalWSControl struct {
	Type  string `json:"type"`
	Cols  int    `json:"cols,omitempty"`
	Rows  int    `json:"rows,omitempty"`
	Data  string `json:"data,omitempty"`
	Title string `json:"title,omitempty"`
}

type terminalWSServer struct {
	mgr     *terminal.Manager
	sm      *socketio.SocketInstance
	handler http.HandlerFunc
}

func newTerminalWSServer(mgr *terminal.Manager) *terminalWSServer {
	sm := socketio.NewSocketInstance()
	srv := &terminalWSServer{
		mgr: mgr,
		sm:  sm,
	}
	sm.On(socketio.EventConnect, srv.onConnect)
	sm.On(socketio.EventDisconnect, srv.onDisconnect)
	sm.On(socketio.EventClose, srv.onDisconnect)
	srv.handler = sm.New()
	return srv
}

func (s *terminalWSServer) Serve(ctx context.Context) error {
	<-ctx.Done()
	_ = s.sm.Shutdown()
	return ctx.Err()
}

func (s *terminalWSServer) ginHandler(noAuth bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !h.AuthorizeWorkbenchGin(c, noAuth) {
			return
		}
		termID := strings.TrimSpace(c.Param("id"))
		if termID == "" || s.mgr == nil {
			c.AbortWithStatusJSON(http.StatusNotFound, gin.H{"message": "terminal not found"})
			return
		}
		if _, ok := s.mgr.Get(termID); !ok {
			c.AbortWithStatusJSON(http.StatusNotFound, gin.H{"message": "terminal not found"})
			return
		}
		// Clone headers and inject the validated terminal ID so evsocket/v2's
		// facade-only EventConnect handler binds to the exact authorized session.
		req := c.Request.Clone(c.Request.Context())
		req.Header = c.Request.Header.Clone()
		req.Header.Set(terminalIDHeader, termID)
		s.handler(c.Writer, req)
	}
}

func (s *terminalWSServer) onConnect(payload *socketio.EventPayload) {
	kws := payload.Kws
	termID := strings.TrimSpace(kws.GetRequestHeader(terminalIDHeader))
	if termID == "" || s.mgr == nil {
		kws.Close()
		return
	}
	sess, ok := s.mgr.Get(termID)
	if !ok {
		s.emitJSON(kws, map[string]any{"type": "error", "message": "terminal not found"})
		kws.Close()
		return
	}

	history, events, unsub := sess.Subscribe()
	stopForward := make(chan struct{})
	var closeOnce sync.Once
	cleanup := func() {
		closeOnce.Do(func() {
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
		var ctrl terminalWSControl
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
		}
	}

	snap := sess.Snapshot()
	s.emitJSON(kws, map[string]any{
		"type":      "ready",
		"id":        snap.ID,
		"title":     snap.Title,
		"directory": snap.Directory,
		"shell":     snap.Shell,
		"cols":      snap.Cols,
		"rows":      snap.Rows,
		"status":    string(snap.Status),
		"exitCode":  snap.ExitCode,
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

	if snap.Status == terminal.StatusExited || snap.Status == terminal.StatusClosed {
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
				case terminal.EventData:
					if len(ev.Data) > 0 {
						if !kws.IsAlive() {
							return
						}
						kws.Emit(ev.Data, socketio.BinaryMessage)
					}
				case terminal.EventTitle:
					s.emitJSON(kws, map[string]any{"type": "title", "title": ev.Title})
				case terminal.EventExit:
					s.emitJSON(kws, map[string]any{"type": "exit", "code": ev.ExitCode})
				}
			}
		}
	}()
}

func (s *terminalWSServer) onDisconnect(payload *socketio.EventPayload) {
	if raw := payload.Kws.GetAttribute("cleanup"); raw != nil {
		if cleanup, ok := raw.(func()); ok {
			cleanup()
		}
	}
}

func (s *terminalWSServer) emitJSON(kws *socketio.WebsocketWrapper, msg map[string]any) {
	raw, err := json.Marshal(msg)
	if err != nil {
		return
	}
	if kws.IsAlive() {
		kws.Emit(raw, socketio.TextMessage)
	}
}
