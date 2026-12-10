package balance

import (
	"context"
	"testing"

	"auth/model"
	"auth/service/provider"
)

func TestAGYUsageParsingAndQuery(t *testing.T) {
	orig := runAGYUsage
	t.Cleanup(func() { runAGYUsage = orig })

	sample := []byte(`{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[
		{"name":"Gemini Models","buckets":[
			{"id":"gemini-weekly","window":"weekly","remaining_fraction":0.84529,"reset_time":"2026-12-15T16:52:35Z"},
			{"id":"gemini-5h","window":"5h","remaining_fraction":0.95866,"reset_time":"2026-12-10T11:11:30Z"}
		]},
		{"name":"Claude and GPT models","buckets":[
			{"id":"3p-weekly","window":"weekly","remaining_fraction":1},
			{"id":"3p-5h","window":"5h","remaining_fraction":1}
		]}
	]}}}`)

	var gotCmd string
	runAGYUsage = func(_ context.Context, cmdName string, _ []string) ([]byte, error) {
		gotCmd = cmdName
		return sample, nil
	}

	c := newClient()
	row := model.ProviderModel{
		ID:        "prv_agy",
		Name:      "agy",
		Type:      "acp",
		Enabled:   true,
		ACPConfig: `{"command":"/usr/local/bin/agy","args":["acp"]}`,
	}
	reading, err := c.query(context.Background(), row, provider.BalanceConfig{Adapter: "agy"})
	if err != nil {
		t.Fatalf("query failed: %v", err)
	}
	if gotCmd != "/usr/local/bin/agy" {
		t.Fatalf("cmd = %q, want /usr/local/bin/agy", gotCmd)
	}
	if len(reading.Entries) != 4 {
		t.Fatalf("entries = %d, want 4", len(reading.Entries))
	}
	// First entry should be Gemini 5h (ordered before weekly).
	e0 := reading.Entries[0]
	if e0.ID != "gemini-5h" || e0.Window != "five_hour" || e0.Label != "Gemini Models" || e0.RemainingPercent != 95.9 || e0.UsedPercent != 4.1 || e0.ResetsAt == nil {
		t.Fatalf("unexpected entry[0]: %+v", e0)
	}
	e1 := reading.Entries[1]
	if e1.ID != "gemini-weekly" || e1.Window != "weekly" || e1.RemainingPercent != 84.5 || e1.UsedPercent != 15.5 || e1.ResetsAt == nil {
		t.Fatalf("unexpected entry[1]: %+v", e1)
	}
	e2 := reading.Entries[2]
	if e2.ID != "3p-5h" || e2.Label != "Claude and GPT models" || e2.RemainingPercent != 100 || e2.UsedPercent != 0 || e2.ResetsAt != nil {
		t.Fatalf("unexpected entry[2]: %+v", e2)
	}
}
