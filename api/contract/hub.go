package contract

import (
	"fmt"
	"strings"
	"sync"
	"time"
)

// This file is the in-process fan-out the event stream reads from.
//
// The SSE handler is mounted by generated code and cannot take a dependency, so
// the hub is package state: whoever produces events calls PublishEvent, and
// every connected stream receives them. A subscriber that cannot keep up loses
// its connection instead of stalling the run that produced them.

const defaultSubscriberBuffer = 4096

var (
	hubMu     sync.Mutex
	hubNextID uint64
	hubSubs   = map[uint64]chan map[string]any{}
)

// nextEventID mints the id an event needs before it leaves the server.
//
// The client turns it into a message id by swapping the prefix
// (SessionMessage.ID.fromEvent), so it has to exist and be unique per event:
// a timeline entry whose id repeats would replace the earlier one.
func nextEventID() string {
	hubMu.Lock()
	defer hubMu.Unlock()
	hubNextID++
	return fmt.Sprintf("evt_%d_%d", time.Now().UnixMilli(), hubNextID)
}

// SubscribeEvents registers a reader and returns its channel.
//
// cancel removes the subscriber; a stream must call it when it ends, or the hub
// keeps a channel nobody reads.
func SubscribeEvents() (<-chan map[string]any, func()) {
	events := make(chan map[string]any, defaultSubscriberBuffer)

	hubMu.Lock()
	id := hubNextID
	hubNextID++
	hubSubs[id] = events
	hubMu.Unlock()

	cancel := func() {
		hubMu.Lock()
		if existing, ok := hubSubs[id]; ok {
			delete(hubSubs, id)
			close(existing)
		}
		hubMu.Unlock()
	}

	return events, cancel
}

// PublishEvent hands one event to every connected stream.
//
// Disconnect a full subscriber so it can resync rather than project across a gap. A slow
// or paused tab must never block an agent turn.
func PublishEvent(event map[string]any) {
	if event == nil {
		return
	}

	hubMu.Lock()
	defer hubMu.Unlock()

	for id, events := range hubSubs {
		select {
		case events <- event:
		default:
			delete(hubSubs, id)
			close(events)
		}
	}
}

// PublishTypedEvent is the common case: an event with a type and a data body.
//
// The id and the creation time are added here rather than by each caller: the
// client requires both on every event it handles, and one caller forgetting
// them crashes the stream reader.
func PublishTypedEvent(eventType string, data map[string]any) {
	publishTypedEvent(eventType, nil, data)
}

// PublishLocatedEvent sends an event scoped to a workspace location.
func PublishLocatedEvent(eventType, directory string, data map[string]any) {
	publishTypedEvent(eventType, map[string]string{"directory": directory}, data)
}

func publishTypedEvent(eventType string, location map[string]string, data map[string]any) {
	event := map[string]any{
		"id": nextEventID(), "type": strings.TrimSpace(eventType), "created": time.Now().UnixMilli(), "data": data,
	}
	if location != nil {
		event["location"] = location
	}
	PublishEvent(event)
}
