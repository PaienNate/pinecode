package contract

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humagin"
	"github.com/gin-gonic/gin"
)

func TestEventHandshakeIdentifiesStream(t *testing.T) {
	router := gin.New()
	RegisterEvent(humagin.New(router, huma.DefaultConfig("events", "1")), nil)
	srv := httptest.NewServer(router)
	defer srv.Close()
	res, err := srv.Client().Get(srv.URL + "/api/event")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	scanner := bufio.NewScanner(res.Body)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		var event struct {
			ID, Type string
			Data     struct{ Stream string }
		}
		if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data:")), &event); err != nil {
			t.Fatal(err)
		}
		if event.ID == "" || event.Type != "server.connected" || event.Data.Stream == "" {
			t.Fatalf("invalid handshake: %s", line)
		}
		return
	}
	t.Fatalf("no handshake: %v", scanner.Err())
}

func TestOverflowClosesOnlySlowSubscription(t *testing.T) {
	events, cancel := SubscribeEvents()
	defer cancel()
	healthy, stop := SubscribeEvents()
	defer stop()
	for i := 0; i <= cap(events); i++ {
		PublishTypedEvent("test", nil)
		<-healthy
	}
	for i := 0; i < cap(events); i++ {
		<-events
	}
	select {
	case _, ok := <-events:
		if ok {
			t.Fatal("overflow did not close stream")
		}
	default:
		t.Fatal("silently dropped event on live stream")
	}
	PublishTypedEvent("after", nil)
	if event := <-healthy; event["type"] != "after" {
		t.Fatal(event)
	}
}

func TestHeartbeatIsOnlyAComment(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ticks := make(chan time.Time, 1)
	ticks <- time.Now()
	var frames []string
	err := writeEventStream(ctx, nil, ticks, "", func(frame string) error {
		frames = append(frames, frame)
		if len(frames) == 2 {
			cancel()
		}
		return nil
	})
	if !errors.Is(err, context.Canceled) || len(frames) != 2 || frames[1] != ": heartbeat\n\n" {
		t.Fatalf("frames=%q err=%v", frames, err)
	}
}
