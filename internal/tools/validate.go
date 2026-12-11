package tools

import (
	"encoding/json"
	"errors"
	"fmt"
)

// Validator checks a tool call's arguments before the tool runs.
//
// The ported tools parse their own arguments and report what is wrong in the
// tool's own words, so the only thing worth rejecting here is a call that is not
// an object at all: that is a malformed call, not a bad value.
type Validator struct{}

// Validate implements piagent.ArgumentValidator.
func (Validator) Validate(_ json.RawMessage, args json.RawMessage) (json.RawMessage, error) {
	if len(args) == 0 {
		return json.RawMessage(`{}`), nil
	}

	var object map[string]json.RawMessage
	if err := json.Unmarshal(args, &object); err != nil {
		return nil, fmt.Errorf("arguments must be a JSON object: %w", err)
	}
	if object == nil {
		return json.RawMessage(`{}`), nil
	}
	if _, malformed := object["__pinecode_invalid_json__"]; malformed {
		return nil, errors.New("tool call arguments were malformed or truncated JSON; re-issue the tool call with valid JSON arguments")
	}

	return args, nil
}
