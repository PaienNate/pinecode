package contractimpl

import (
	"context"
	"testing"

	"auth/api/contract"
)

func TestActiveAnswersFromRunRegistry(t *testing.T) {
	r := newRunRegistry()
	run := New(Deps{Runs: r})
	r.begin("running", nil, func() {})
	get := func() map[string]contract.JSONValue {
		t.Helper()
		v, err := run(context.Background(), "session.active", &contract.SessionActiveRequest{})
		if err != nil || v == nil {
			t.Fatalf("active: %v, %v", v, err)
		}
		return v.(*contract.SessionActiveResponse).Body.Data
	}
	if _, ok := get()["running"]; !ok {
		t.Fatal("missing active session")
	}
	r.end("running")
	if len(get()) != 0 {
		t.Fatal("stale active session")
	}
}
