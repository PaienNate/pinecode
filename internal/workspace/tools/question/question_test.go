package question

import (
	"context"
	"strings"
	"testing"

	"auth/internal/workspace/tooling"
)

func asker(result tooling.QuestionAnswer) tooling.AskQuestions {
	return func(context.Context, []tooling.QuestionPrompt) (tooling.QuestionAnswer, error) {
		return result, nil
	}
}

func TestAskToolReturnsTheAnswersPairedWithTheQuestions(t *testing.T) {
	env := &tooling.Env{AskQuestions: asker(tooling.QuestionAnswer{
		Answers: [][]string{{"Postgres"}, {"Redis", "Memcached"}},
	})}

	out, err := executeAsk(context.Background(), `{"questions":[
		{"question":"Which database?","options":[{"label":"Postgres"}]},
		{"question":"Which cache?","multiple":true,"options":[{"label":"Redis"},{"label":"Memcached"}]}
	]}`, env)
	if err != nil {
		t.Fatalf("executeAsk: %v", err)
	}

	for _, want := range []string{`"Which database?"="Postgres"`, `"Which cache?"="Redis, Memcached"`} {
		if !strings.Contains(out, want) {
			t.Errorf("output %q is missing %q", out, want)
		}
	}
}

// The custom key defaults to true: a reader may always answer in their own words
// unless the model turned it off.
func TestAskToolLeavesCustomOnWhenTheModelOmitsIt(t *testing.T) {
	var seen []tooling.QuestionPrompt
	env := &tooling.Env{AskQuestions: func(_ context.Context, prompts []tooling.QuestionPrompt) (tooling.QuestionAnswer, error) {
		seen = prompts
		return tooling.QuestionAnswer{Answers: [][]string{{"a"}}}, nil
	}}

	if _, err := executeAsk(context.Background(),
		`{"questions":[{"question":"q","options":[{"label":"a"}]}]}`, env); err != nil {
		t.Fatalf("executeAsk: %v", err)
	}
	if len(seen) != 1 || !seen[0].Custom {
		t.Fatalf("prompts = %+v, want custom to default to true", seen)
	}

	seen = nil
	if _, err := executeAsk(context.Background(),
		`{"questions":[{"question":"q","custom":false,"options":[{"label":"a"}]}]}`, env); err != nil {
		t.Fatalf("executeAsk: %v", err)
	}
	if len(seen) != 1 || seen[0].Custom {
		t.Fatalf("prompts = %+v, want custom false to be honoured", seen)
	}
}

// Models write this argument as a bare object and as a JSON string in a JSON
// string; a strict decode would turn each into a tool error they cannot fix.
func TestAskToolReadsTheEncodingsModelsProduce(t *testing.T) {
	encodings := []string{
		`{"questions":{"question":"q","options":[{"label":"a"}]}}`,
		`{"questions":"[{\"question\":\"q\",\"options\":[{\"label\":\"a\"}]}]"}`,
		`{"questions":"{\"question\":\"q\",\"options\":[{\"label\":\"a\"}]}"}`,
	}
	env := &tooling.Env{AskQuestions: asker(tooling.QuestionAnswer{Answers: [][]string{{"a"}}})}

	for _, raw := range encodings {
		if _, err := executeAsk(context.Background(), raw, env); err != nil {
			t.Errorf("executeAsk(%s) = %v, want it accepted", raw, err)
		}
	}
}

func TestAskToolRejectsAnEmptyBatchAndAMissingOption(t *testing.T) {
	env := &tooling.Env{AskQuestions: asker(tooling.QuestionAnswer{})}

	for _, raw := range []string{
		`{"questions":[]}`,
		`{"questions":[{"question":"q","options":[]}]}`,
		`{"questions":[{"question":"","options":[{"label":"a"}]}]}`,
		`{"questions":[{"question":"q","options":[{"label":""}]}]}`,
	} {
		if _, err := executeAsk(context.Background(), raw, env); err == nil {
			t.Errorf("executeAsk(%s) accepted an argument it must refuse", raw)
		}
	}
}

func TestAskToolRefusesWithoutAClient(t *testing.T) {
	_, err := executeAsk(context.Background(),
		`{"questions":[{"question":"q","options":[{"label":"a"}]}]}`, &tooling.Env{})
	if err == nil {
		t.Fatal("expected a refusal when no client can answer")
	}
}

func TestFormatNamesAnUnansweredQuestion(t *testing.T) {
	got := Format(
		[]tooling.QuestionPrompt{{Question: "q1"}, {Question: "q2"}},
		tooling.QuestionAnswer{Answers: [][]string{{"a"}}},
	)
	if !strings.Contains(got, `"q2"="Unanswered"`) {
		t.Errorf("Format = %q, want the second question reported as unanswered", got)
	}
}
