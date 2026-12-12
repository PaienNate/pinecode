package user

import (
	"errors"
	"testing"
	"time"

	"auth/internal/host/kvstore"
)

func TestSigninThrottle(t *testing.T) {
	const ip = "192.0.2.1"
	signinThrottleStore.Lock()
	signinThrottleStore.items = make(map[string]*signinAttempt)
	signinThrottleStore.nextCleanup = time.Now().Add(signinThrottleTTL)
	signinThrottleStore.Unlock()

	for range signinThrottleMaxFailures {
		if err := CheckSigninAllowed("Alice", ip); err != nil {
			t.Fatalf("unexpected early throttle: %v", err)
		}
		RecordSigninFailure(" Alice ", ip)
	}
	if err := CheckSigninAllowed("alice", ip); !errors.Is(err, ErrTooManyRequests) {
		t.Fatalf("throttle error = %v, want ErrTooManyRequests", err)
	}

	RecordSigninSuccess("alice", ip)
	if err := CheckSigninAllowed("alice", ip); err != nil {
		t.Fatalf("successful login did not clear throttle: %v", err)
	}

	// Empty IP must not cause cross-account IP throttling
	for range signinThrottleMaxIPFailures {
		RecordSigninFailure("bob", "")
	}
	if err := CheckSigninAllowed("charlie", ""); err != nil {
		t.Fatalf("empty IP unexpectedly throttled unrelated user: %v", err)
	}

	// Real IP throttle across different accounts
	const attackerIP = "198.51.100.9"
	for range signinThrottleMaxIPFailures {
		RecordSigninFailure("victim-1", attackerIP)
	}
	if err := CheckSigninAllowed("victim-2", attackerIP); !errors.Is(err, ErrTooManyRequests) {
		t.Fatalf("IP throttle error = %v, want ErrTooManyRequests", err)
	}
}

func TestSigninThrottleWithKVStore(t *testing.T) {
	store := kvstore.NewMemoryStore()
	SetSigninThrottleStore(store)
	defer SetSigninThrottleStore(nil)

	const ip = "203.0.113.42"
	for range signinThrottleMaxFailures {
		if err := CheckSigninAllowed("Bob", ip); err != nil {
			t.Fatalf("unexpected early throttle: %v", err)
		}
		RecordSigninFailure("bob", ip)
	}
	if err := CheckSigninAllowed("bob", ip); !errors.Is(err, ErrTooManyRequests) {
		t.Fatalf("expected ErrTooManyRequests from KV store, got %v", err)
	}

	// Clearing local memory map simulates a restart: KV store must still block.
	signinThrottleStore.Lock()
	signinThrottleStore.items = make(map[string]*signinAttempt)
	signinThrottleStore.Unlock()
	if err := CheckSigninAllowed("bob", ip); !errors.Is(err, ErrTooManyRequests) {
		t.Fatalf("throttle lost after memory clear: got %v", err)
	}

	RecordSigninSuccess("bob", ip)
	if err := CheckSigninAllowed("bob", ip); err != nil {
		t.Fatalf("successful login did not clear KV throttle: %v", err)
	}
}
