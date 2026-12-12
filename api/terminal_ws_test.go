package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	socketio "github.com/PaienNate/pineutil/evsocket/v2"
	"github.com/gin-gonic/gin"

	"auth/internal/workspace/terminal"
)

func TestTerminalWSBinaryAndControlRoundTrip(t *testing.T) {
	t.Parallel()

	gin.SetMode(gin.TestMode)
	mgr := terminal.NewManager(terminal.ManagerConfig{})
	defer mgr.Shutdown()

	sess, err := mgr.Create(context.Background(), terminal.CreateParams{
		Directory: t.TempDir(),
		Title:     "WS Test",
		Cols:      100,
		Rows:      30,
	})
	if err != nil {
		t.Fatalf("create terminal: %v", err)
	}
	termID := sess.Snapshot().ID

	wsSrv := newTerminalWSServer(mgr)
	defer func() { _ = wsSrv.sm.Shutdown() }()

	router := gin.New()
	router.GET("/api/terminal/ws/:id", wsSrv.ginHandler(true))

	httpSrv := httptest.NewServer(router)
	defer httpSrv.Close()

	wsURL := "ws" + strings.TrimPrefix(httpSrv.URL, "http") + "/api/terminal/ws/" + termID
	clientMgr := socketio.NewSocketInstance()
	defer func() { _ = clientMgr.Shutdown() }()

	readyCh := make(chan map[string]any, 1)
	pongCh := make(chan struct{}, 1)
	var outMu sync.Mutex
	var outBuf bytes.Buffer
	echoSeen := make(chan struct{}, 1)

	client := clientMgr.NewClient(wsURL, socketio.ClientOptions{
		RequestHeader: http.Header{"Origin": []string{httpSrv.URL}},
	})
	client.OnTextMessage = func(msg string) {
		var parsed map[string]any
		if json.Unmarshal([]byte(msg), &parsed) != nil {
			return
		}
		switch parsed["type"] {
		case "ready":
			select {
			case readyCh <- parsed:
			default:
			}
		case "pong":
			select {
			case pongCh <- struct{}{}:
			default:
			}
		}
	}
	client.OnBinaryMessage = func(data []byte) {
		outMu.Lock()
		outBuf.Write(data)
		matched := strings.Contains(outBuf.String(), "evsocket-v2-pty-ok")
		outMu.Unlock()
		if matched {
			select {
			case echoSeen <- struct{}{}:
			default:
			}
		}
	}

	if err := client.Connect(); err != nil {
		t.Fatalf("evsocket/v2 connect failed: %v", err)
	}
	defer client.Close()

	select {
	case ready := <-readyCh:
		if ready["id"] != termID {
			t.Fatalf("ready id = %v, want %s", ready["id"], termID)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for ready frame")
	}

	// Send control frames (ping + resize).
	client.Emit([]byte(`{"type":"ping"}`), socketio.TextMessage)
	select {
	case <-pongCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for pong frame")
	}
	client.Emit([]byte(`{"type":"resize","cols":120,"rows":36}`), socketio.TextMessage)

	// Send binary PTY input and verify binary echo output.
	client.Emit([]byte("echo evsocket-v2-pty-ok\r"), socketio.BinaryMessage)
	select {
	case <-echoSeen:
	case <-time.After(5 * time.Second):
		outMu.Lock()
		got := outBuf.String()
		outMu.Unlock()
		t.Fatalf("timed out waiting for binary PTY echo; got=%q", got)
	}
}
