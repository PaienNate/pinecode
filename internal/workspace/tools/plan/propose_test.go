package plan

import (
	"context"
	"strings"
	"testing"

	"auth/internal/workspace/tooling"
)

func TestProposeRejectsWhenPlanModeIsInactive(t *testing.T) {
	tool := ProposeTool()
	_, err := tool.Execute(context.Background(), `{"slug":"sample"}`, &tooling.Env{})
	if err == nil || !strings.Contains(err.Error(), "plan mode is not active") {
		t.Fatalf("expected inactive plan mode error, got %v", err)
	}
}

func TestProposeDelegatesWhenPlanModeIsActive(t *testing.T) {
	tool := ProposeTool()
	called := ""
	out, err := tool.Execute(context.Background(), `{"slug":"my-plan"}`, &tooling.Env{
		PlanMode: true,
		ProposePlan: func(_ context.Context, slug string) (string, error) {
			called = slug
			return "approved", nil
		},
	})
	if err != nil || called != "my-plan" || out != "approved" {
		t.Fatalf("propose = %q, %v (slug=%q)", out, err, called)
	}
}
