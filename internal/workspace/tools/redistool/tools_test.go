package redistool

import (
	"testing"
)

func TestCommandClassification(t *testing.T) {
	t.Parallel()
	for _, cmd := range []string{"GET", "hgetall", "SCAN", "TTL", "INFO", "PING"} {
		if !IsReadOnlyCommand(cmd) {
			t.Errorf("expected %q to be read-only", cmd)
		}
	}
	for _, cmd := range []string{"SET", "DEL", "HSET", "EXPIRE", "FLUSHALL"} {
		if IsReadOnlyCommand(cmd) {
			t.Errorf("expected %q NOT to be read-only", cmd)
		}
	}
	for _, cmd := range []string{"FLUSHALL", "flushdb", "SHUTDOWN", "CONFIG", "EVAL", "KEYS"} {
		if ok, reason := IsDangerousCommand(cmd); !ok || reason == "" {
			t.Errorf("expected %q to be classified dangerous", cmd)
		}
	}
	if ok, _ := IsDangerousCommand("SET"); ok {
		t.Errorf("expected SET not to be classified dangerous")
	}
}
