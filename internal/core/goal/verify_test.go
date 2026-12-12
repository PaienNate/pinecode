package goal

import (
	"errors"
	"testing"
)

func TestGoalVerify(t *testing.T) {
	for _, tc := range []struct {
		enabled         bool
		initial, review string
		fail            bool
		calls           int
		want            string
		verified        bool
	}{{false, "met", "", false, 0, "met", false}, {true, "not_met", "", false, 0, "not_met", false}, {true, "met", "not_met", false, 1, "not_met", false}, {true, "met", "met", false, 1, "met", true}, {true, "met", "", true, 1, "paused", false}} {
		calls := 0
		got, err := Verify(Verdict{Verdict: tc.initial}, tc.enabled, func() (Verdict, error) {
			calls++
			if tc.fail {
				return Verdict{}, errors.New("unavailable")
			}
			return Verdict{Verdict: tc.review}, nil
		})
		if calls != tc.calls {
			t.Fatal(tc, calls)
		}
		if tc.fail {
			if err == nil {
				t.Fatal("accepted unavailable verifier")
			}
			continue
		}
		if err != nil || got.Verdict != tc.want || got.Verified != tc.verified {
			t.Fatalf("%+v: %+v %v", tc, got, err)
		}
	}
}
