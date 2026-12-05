package tooling

import "context"

// QuestionOption is one choice offered to the reader.
type QuestionOption struct {
	// Label is the text the reader picks; it is also the answer value.
	Label string
	// Description explains the choice.
	Description string
}

// QuestionPrompt is one question the model asks mid-turn.
//
// It is deliberately a plain struct rather than a contract type: the tool
// package builds prompts, the runner turns them into a form the session UI can
// render, and neither has to know the other.
type QuestionPrompt struct {
	// Header is the short label above the question.
	Header string
	// Question is the question itself.
	Question string
	// Options are the choices.
	Options []QuestionOption
	// Multiple allows more than one answer.
	Multiple bool
	// Custom allows a typed answer besides the options. It defaults to true at
	// the tool boundary: a reader may always answer in their own words unless
	// the model turned that off.
	Custom bool
}

// QuestionAnswer is what the reader did with a batch of prompts.
type QuestionAnswer struct {
	// Answers holds the labels chosen for each prompt, in the order the prompts
	// were asked. A prompt the reader skipped has an empty slice.
	Answers [][]string
	// Cancelled reports that the reader dismissed the questions instead of
	// answering them.
	Cancelled bool
	// Message carries the reader's note on a cancellation, when the surface sent
	// one. It is model-facing feedback: the model continues with it in mind.
	Message string
}

// AskQuestions asks the reader and waits for an answer.
//
// It blocks the tool call until the session UI replies, the reader cancels, or
// the turn's context ends. Nil where no client can answer, in which case the
// `question` tool refuses the call rather than hanging.
type AskQuestions func(ctx context.Context, prompts []QuestionPrompt) (QuestionAnswer, error)
