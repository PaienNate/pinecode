package canvas

import (
	"testing"
	"time"
)

func TestCanvasLeaseRenewal(t *testing.T) {
	leases := NewLeases()
	now := time.Unix(1, 0)
	claim := Claim{Session: "session", File: "board.canvas", Frame: "frame", Stamp: "version"}
	token := leases.Open("", claim, now)
	if got := leases.Open(token, claim, now.Add(4*time.Minute)); got != token {
		t.Fatal("renewal replaced the iframe address")
	}
	after := now.Add(CapabilityTTL + time.Second)
	if got, ok := leases.Get(token, after); !ok || got != claim {
		t.Fatal("renewed address expired at its original deadline")
	}
	changed := claim
	changed.Stamp = "next"
	if leases.Open(token, changed, after) == token {
		t.Fatal("new resource version reused address")
	}
	if !leases.Report(token, after, true, func() {}) {
		t.Fatal("close failed")
	}
	if leases.Report(token, after, false, func() { t.Fatal("closed lease published report") }) {
		t.Fatal("late report accepted")
	}
	abandoned := leases.Open("", claim, now)
	if _, ok := leases.Get(abandoned, after); ok {
		t.Fatal("unrenewed address did not expire")
	}
}
