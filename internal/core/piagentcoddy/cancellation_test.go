package piagentcoddy

import (
	"context"
	"errors"
	"testing"

	piagent "github.com/PaienNate/pineagent"
)

func TestStreamPreservesCancellationCause(t *testing.T) {
	for _, source := range []string{"caller", "provider"} {
		t.Run(source, func(t *testing.T) {
			ctx, cancel := context.WithCancelCause(context.Background())
			defer cancel(nil)
			reason := context.Canceled
			p := &fakeProvider{err: context.Canceled}
			if source == "caller" {
				p.block = true
				reason = errors.New("成员派工到期")
			}
			s := newStream(ctx, p, testModel, nil, nil, piagent.StreamOptions{})
			defer s.Close()
			if source == "caller" {
				cancel(reason)
			}
			if _, err := s.Next(); !errors.Is(err, reason) {
				t.Fatalf("got %v, want %v", err, reason)
			}
		})
	}
}
