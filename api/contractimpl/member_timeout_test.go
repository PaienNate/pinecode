package contractimpl

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestMemberDeadlineStaysLocal(t *testing.T) {
	parent, stop := context.WithCancel(context.Background())
	defer stop()
	ctx, release := memberContext(parent, time.Millisecond)
	defer release()
	select {
	case <-ctx.Done():
	case <-time.After(time.Second):
		t.Fatal("member deadline ignored")
	}
	if parent.Err() != nil || !strings.Contains(context.Cause(ctx).Error(), "超时") {
		t.Fatalf("parent=%v child=%v", parent.Err(), context.Cause(ctx))
	}
	next, finish := memberContext(parent, 0)
	defer finish()
	if _, ok := next.Deadline(); ok {
		t.Fatal("unexpected deadline")
	}
	stop()
	if !errors.Is(context.Cause(next), context.Canceled) {
		t.Fatal(context.Cause(next))
	}
}
