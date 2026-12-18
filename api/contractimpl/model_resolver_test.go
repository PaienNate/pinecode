package contractimpl

import (
	"testing"

	piagent "github.com/PaienNate/pineagent"

	"auth/internal/host/agentconfig"
	"auth/internal/llm"
	"auth/model"
)

// The provider seam used to ignore the reference it was handed and return the
// one provider resolved at prompt start. A model change at a turn boundary then
// renamed the model on the wire while the request kept going to the old
// endpoint — same credential, same base URL, same wire API. These pin the seam
// that makes a swap real.

func TestModelResolverResolvesPerReference(t *testing.T) {
	first := model.ProviderModel{ID: "prv_1", Name: "relay-a", Type: "openai", APIKey: "sk-a", BaseURL: "http://127.0.0.1:1/v1"}
	second := model.ProviderModel{ID: "prv_2", Name: "relay-b", Type: "openai", APIKey: "sk-b", BaseURL: "http://127.0.0.1:2/v1"}

	resolver := newModelResolver([]model.ProviderModel{first, second}, "")

	a, err := resolver.Resolve(piagent.ModelRef{Provider: first.ID, ID: "model-a"})
	if err != nil {
		t.Fatalf("resolve first: %v", err)
	}
	b, err := resolver.Resolve(piagent.ModelRef{Provider: second.ID, ID: "model-b"})
	if err != nil {
		t.Fatalf("resolve second: %v", err)
	}

	if a == b {
		t.Fatal("both references resolved to the same provider; the seam still ignores its argument")
	}
}

// Resolving one reference twice must not rebuild the provider: the loop
// resolves before every request, and a fresh HTTP client each time would drop
// the connection pool.
func TestModelResolverCachesPerReference(t *testing.T) {
	row := model.ProviderModel{ID: "prv_1", Name: "relay", Type: "openai", BaseURL: "http://127.0.0.1:1/v1"}
	resolver := newModelResolver([]model.ProviderModel{row}, "")
	ref := piagent.ModelRef{Provider: row.ID, ID: "model-a"}

	first, err := resolver.Resolve(ref)
	if err != nil {
		t.Fatalf("first resolve: %v", err)
	}
	second, err := resolver.Resolve(ref)
	if err != nil {
		t.Fatalf("second resolve: %v", err)
	}

	if first != second {
		t.Error("the same reference built two providers")
	}
}

// seed exists so the model a turn starts on is the very provider the prompt
// path already built, not an equal-looking second one.
func TestModelResolverSeedWinsOverBuild(t *testing.T) {
	row := model.ProviderModel{ID: "prv_1", Name: "relay", Type: "openai", BaseURL: "http://127.0.0.1:1/v1"}
	resolver := newModelResolver([]model.ProviderModel{row}, "")
	ref := piagent.ModelRef{Provider: row.ID, ID: "model-a"}

	seeded := buildTestProvider(t, row, "model-a")
	resolver.seed(ref, seeded)

	got, err := resolver.Resolve(ref)
	if err != nil {
		t.Fatalf("resolve seeded: %v", err)
	}
	if got != seeded {
		t.Error("resolve rebuilt a seeded provider")
	}
}

// target is what the fold paths read. It has to follow the last resolved
// reference, or a hand-off leaves compaction measuring against the model the
// turn left.
func TestModelResolverTargetFollowsTheLastResolve(t *testing.T) {
	first := model.ProviderModel{ID: "prv_1", Name: "relay-a", Type: "openai", BaseURL: "http://127.0.0.1:1/v1"}
	second := model.ProviderModel{ID: "prv_2", Name: "relay-b", Type: "openai", BaseURL: "http://127.0.0.1:2/v1"}
	resolver := newModelResolver([]model.ProviderModel{first, second}, "")

	resolver.seed(piagent.ModelRef{Provider: first.ID, ID: "model-a"}, buildTestProvider(t, first, "model-a"))

	before, _, _, err := resolver.target()
	if err != nil {
		t.Fatalf("target before the swap: %v", err)
	}
	if before.ID != "model-a" {
		t.Fatalf("target before the swap = %q, want model-a", before.ID)
	}

	if _, err := resolver.Resolve(piagent.ModelRef{Provider: second.ID, ID: "model-b"}); err != nil {
		t.Fatalf("resolve after the swap: %v", err)
	}

	after, _, _, err := resolver.target()
	if err != nil {
		t.Fatalf("target after the swap: %v", err)
	}
	if after.ID != "model-b" || after.Provider != second.ID {
		t.Errorf("target = %s/%s, want %s/model-b", after.Provider, after.ID, second.ID)
	}
}

// A reference naming a row this deployment no longer has must say so rather
// than fall back to the provider the turn started on.
func TestModelResolverRejectsAnUnknownProvider(t *testing.T) {
	resolver := newModelResolver(nil, "")

	if _, err := resolver.Resolve(piagent.ModelRef{Provider: "prv_gone", ID: "m"}); err == nil {
		t.Fatal("an unknown provider row resolved")
	}
}

func TestModelResolverSetCurrentTargetChangesThinkingAndCacheKey(t *testing.T) {
	row := model.ProviderModel{ID: "prv_1", Name: "relay", Type: "openai", BaseURL: "http://127.0.0.1:1/v1"}
	ref := piagent.ModelRef{Provider: row.ID, ID: "model-a"}
	resolver := newModelResolver([]model.ProviderModel{row}, `{"providerID":"prv_1","modelID":"model-a","variant":"high"}`)

	highProvider, err := resolver.Resolve(ref)
	if err != nil {
		t.Fatalf("resolve high: %v", err)
	}

	resolver.setCurrentTarget(ref, "low")
	lowProvider, err := resolver.Resolve(ref)
	if err != nil {
		t.Fatalf("resolve low: %v", err)
	}
	if highProvider == lowProvider {
		t.Fatal("same-model thinking change reused the cached provider for the old thinking level")
	}
}

func buildTestProvider(t *testing.T, row model.ProviderModel, modelID string) llm.Provider {
	t.Helper()
	provider, err := llm.NewProvider(providerInputFromRow(row, modelID, agentconfig.ModelSettings{}))
	if err != nil {
		t.Fatalf("build provider for %s: %v", row.Name, err)
	}
	return provider
}
