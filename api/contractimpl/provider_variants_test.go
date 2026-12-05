package contractimpl

import (
	"testing"

	"auth/api/contract"
	"auth/internal/agentconfig"
)

// A model the reader configured has to offer exactly those levels, or the
// composer's reasoning selector has nothing to show for it.
func TestModelVariantsFromReflectsConfiguredLevels(t *testing.T) {
	settings := agentconfig.ModelSettings{
		ReasoningLevels:   []string{"low", "high"},
		ReasoningDefault:  "high",
		AllowReasoningOff: true,
	}

	got := modelVariantsFrom(settings)
	want := []string{"low", "high", "off"}

	if len(got) != len(want) {
		t.Fatalf("variants = %v, want %v", idsOf(got), want)
	}
	for index, level := range want {
		if got[index].ID != level {
			t.Fatalf("variant %d = %q, want %q (all: %v)", index, got[index].ID, level, idsOf(got))
		}
	}
}

// A level that is only configured as the default still has to be selectable, and
// the picker needs the defaults around it: a default with no list is the
// configuration that showed nothing before.
func TestModelVariantsFromCoversDefaultOnlyConfiguration(t *testing.T) {
	got := modelVariantsFrom(agentconfig.ModelSettings{ReasoningDefault: "medium"})
	want := []string{"low", "medium", "high"}

	if len(got) != len(want) {
		t.Fatalf("variants = %v, want %v", idsOf(got), want)
	}
	for index, level := range want {
		if got[index].ID != level {
			t.Fatalf("variant %d = %q, want %q (all: %v)", index, got[index].ID, level, idsOf(got))
		}
	}
}

// A model nobody configured keeps no variants: offering levels would send a
// reasoning effort to providers that reject it.
func TestModelVariantsFromIsEmptyWithoutConfiguration(t *testing.T) {
	if got := modelVariantsFrom(agentconfig.ModelSettings{}); len(got) != 0 {
		t.Fatalf("variants = %v, want none", idsOf(got))
	}
}

// The composer's reasoning selector only appears for a model that reports a
// reasoning field or a variant, so variants have to carry the compatibility.
func TestModelCompatibilityFollowsVariants(t *testing.T) {
	if modelCompatibility(nil) != nil {
		t.Fatal("a model without variants must report no compatibility")
	}

	compatibility := modelCompatibility([]contract.ModelVariant{{ID: "high"}})
	if compatibility == nil || compatibility.ReasoningField == nil {
		t.Fatal("a model with variants must report a reasoning field")
	}
}

// The level the composer picked for a session has to reach the request, or the
// selector changes nothing about how the model answers.
func TestApplySessionVariantOverridesTheModelDefault(t *testing.T) {
	settings := agentconfig.ModelSettings{ReasoningDefault: "low"}

	got := applySessionVariant(settings, `{"providerID":"p","modelID":"m","variant":"high"}`)
	if got.ReasoningDefault != "high" {
		t.Fatalf("reasoning default = %q, want high", got.ReasoningDefault)
	}
}

// `off` is the composer's name for no reasoning; a provider is turned off by
// sending no effort at all, not by sending the word.
func TestApplySessionVariantTranslatesOffToNoEffort(t *testing.T) {
	got := applySessionVariant(agentconfig.ModelSettings{ReasoningDefault: "low"}, `{"variant":"off"}`)
	if got.ReasoningDefault != "" {
		t.Fatalf("reasoning default = %q, want empty", got.ReasoningDefault)
	}
}

// A session with no level of its own keeps the model's configured default.
func TestApplySessionVariantKeepsTheDefaultWithoutAVariant(t *testing.T) {
	got := applySessionVariant(agentconfig.ModelSettings{ReasoningDefault: "medium"}, `{"modelID":"m"}`)
	if got.ReasoningDefault != "medium" {
		t.Fatalf("reasoning default = %q, want medium", got.ReasoningDefault)
	}
}

func idsOf(variants []contract.ModelVariant) []string {
	out := make([]string, 0, len(variants))
	for _, variant := range variants {
		out = append(out, variant.ID)
	}
	return out
}
