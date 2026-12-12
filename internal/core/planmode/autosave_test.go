package planmode

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPlanSaveFileName(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"pyo3-methods", "PYO3_METHODS_PLAN.md"},
		{"plan", "PLAN.md"},
		{"", "PLAN.md"},
		{"auth_plan", "AUTH_PLAN.md"},
		{"a-very-long-feature-name-that-exceeds-the-thirty-two-character-limit", "A_VERY_LONG_FEATURE_NAME_THAT_PLAN.md"},
	}
	for _, tc := range cases {
		if got := PlanSaveFileName(tc.in); got != tc.want {
			t.Errorf("PlanSaveFileName(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestAutosaveApprovedPlanCollisionsAndDisabled(t *testing.T) {
	cwd := t.TempDir()

	if path, err := AutosaveApprovedPlan(false, "", cwd, "sample", "# Plan"); err != nil || path != "" {
		t.Fatalf("disabled autosave = %q, %v", path, err)
	}
	if path, err := AutosaveApprovedPlan(true, "", cwd, "sample", "   "); err != nil || path != "" {
		t.Fatalf("blank content autosave = %q, %v", path, err)
	}

	first, err := AutosaveApprovedPlan(true, "", cwd, "sample", "# First Plan\n")
	if err != nil {
		t.Fatalf("first autosave: %v", err)
	}
	if filepath.Base(first) != "SAMPLE_PLAN.md" {
		t.Fatalf("first filename = %q", first)
	}
	second, err := AutosaveApprovedPlan(true, "", cwd, "sample", "# Second Plan\n")
	if err != nil {
		t.Fatalf("second autosave: %v", err)
	}
	if filepath.Base(second) != "SAMPLE_PLAN-1.md" {
		t.Fatalf("collision filename = %q, want SAMPLE_PLAN-1.md", second)
	}

	got1, _ := os.ReadFile(first)
	got2, _ := os.ReadFile(second)
	if string(got1) != "# First Plan\n" || string(got2) != "# Second Plan\n" {
		t.Fatalf("contents = %q, %q", got1, got2)
	}
}

func TestYoloHandoffPromptNamesPlanFile(t *testing.T) {
	prompt := YoloHandoffPrompt("my-feature")
	if !strings.Contains(prompt, "local://my-feature-plan.md") || !strings.Contains(prompt, "full tool access restored") {
		t.Fatalf("unexpected yolo handoff prompt: %q", prompt)
	}
}
