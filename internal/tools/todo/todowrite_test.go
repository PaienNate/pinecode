package todo

import (
	"context"
	"strings"
	"testing"
)

func TestWriteToolEchoesTheListIntoASummary(t *testing.T) {
	out, err := executeWrite(context.TODO(), `{"todos":[
		{"content":"rename tools","status":"completed"},
		{"content":"add todowrite","status":"in_progress"},
		{"content":"add webfetch","status":"pending"}
	]}`, nil)
	if err != nil {
		t.Fatalf("executeWrite: %v", err)
	}

	for _, want := range []string{"1/3 completed", "1 in progress", "1 pending", `"add todowrite"`} {
		if !strings.Contains(out, want) {
			t.Errorf("summary %q is missing %q", out, want)
		}
	}
}

func TestWriteToolRejectsAnUnknownStatus(t *testing.T) {
	_, err := executeWrite(context.TODO(), `{"todos":[{"content":"x","status":"doing"}]}`, nil)
	if err == nil {
		t.Fatal("expected an error for an unknown status")
	}
}

func TestWriteToolRejectsAMissingList(t *testing.T) {
	if _, err := executeWrite(context.TODO(), `{}`, nil); err == nil {
		t.Fatal("expected an error when todos is absent")
	}
}

func TestSummarizeReportsAnEmptyList(t *testing.T) {
	if got := Summarize(nil); got != "Todos cleared" {
		t.Errorf("Summarize(nil) = %q, want %q", got, "Todos cleared")
	}
}
