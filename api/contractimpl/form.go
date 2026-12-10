package contractimpl

import (
	"context"
	"errors"

	"auth/api/contract"
	"auth/internal/form"
	"auth/internal/tooling"
	"auth/model"
)

// forms holds the questions waiting for the reader, process-wide, the way
// permissions holds the approvals waiting for one.
var forms = form.New()

// askQuestions is the tool-facing end of a question: it turns the prompts the
// model wrote into a form the session UI renders, and blocks until the reader
// answers it.
//
// The field keys are positional ("q0", "q1"), which is what lets the answer be
// matched back to the prompt it belongs to without trusting the model's text.
func askQuestions(sessionID string) tooling.AskQuestions {
	return func(ctx context.Context, prompts []tooling.QuestionPrompt) (tooling.QuestionAnswer, error) {
		fields := make([]form.Field, 0, len(prompts))
		for index, prompt := range prompts {
			options := make([]form.Option, 0, len(prompt.Options))
			for _, option := range prompt.Options {
				options = append(options, form.Option{Label: option.Label, Description: option.Description})
			}

			kind := "string"
			if prompt.Multiple {
				kind = "multiselect"
			}
			fields = append(fields, form.Field{
				Key:         questionKey(index),
				Title:       prompt.Header,
				Description: prompt.Question,
				Kind:        kind,
				Options:     options,
				Custom:      prompt.Custom,
			})
		}

		result := forms.Ask(ctx, form.Form{
			SessionID: sessionID,
			Title:     "Questions",
			Fields:    fields,
			Metadata:  map[string]any{"kind": "question"},
		})

		answers := make([][]string, len(prompts))
		for index := range prompts {
			if values, ok := result.Answer[questionKey(index)]; ok && values != nil {
				answers[index] = values
			} else {
				answers[index] = []string{}
			}
		}

		return tooling.QuestionAnswer{
			Answers:   answers,
			Cancelled: result.Cancelled,
			Message:   result.Message,
		}, nil
	}
}

// questionKey names the field of the prompt at index: the contract's answer map
// is keyed by it.
func questionKey(index int) string {
	return "q" + itoa(index)
}

// itoa is strconv.Itoa without the import in the hot path of a doc comment.
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	pos := len(buf)
	for n > 0 {
		pos--
		buf[pos] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[pos:])
}

// sessionFormList lists one session's waiting forms.
func (d Deps) sessionFormList(in any) (any, error) {
	req, ok := in.(*contract.SessionFormListRequest)
	if !ok {
		return nil, humaBadRequest("invalid form list request")
	}

	out := &contract.SessionFormListResponse{}
	out.Body.Data = formInfos(forms.Pending(req.SessionID))

	return out, nil
}

// formList lists every waiting form for the requested location directory.
func (d Deps) formList(in any) (any, error) {
	dir, err := d.resolve(requestedDirectory(in))
	if err != nil {
		return nil, err
	}

	pending := forms.Pending("")
	if rdb, dbErr := d.rdb(); dbErr == nil && requestedDirectory(in) != "" && len(pending) > 0 {
		filtered := make([]form.Form, 0, len(pending))
		for _, item := range pending {
			if item.SessionID == "global" || item.SessionID == "" {
				filtered = append(filtered, item)
				continue
			}
			var row model.SessionModel
			if err := rdb.Select("directory").Where("id = ?", item.SessionID).First(&row).Error; err == nil {
				if row.Directory == dir {
					filtered = append(filtered, item)
				}
			}
		}
		pending = filtered
	}

	out := &contract.FormListResponse{}
	out.Body.Data = formInfos(pending)
	out.Body.Location = contract.LocationPublicRef{Directory: contract.AbsolutePath(dir)}

	return out, nil
}

// sessionFormReply answers a waiting form.
func (d Deps) sessionFormReply(in any) (any, error) {
	req, ok := in.(*contract.SessionFormReplyRequest)
	if !ok {
		return nil, humaBadRequest("invalid form reply request")
	}

	if err := forms.Reply(req.SessionID, string(req.FormID), normalizeFormAnswer(req.Body.Answer)); err != nil {
		return nil, formAnswerFailure(string(req.FormID), err)
	}

	return &contract.SessionFormReplyResponse{}, nil
}

// sessionFormCancel withdraws a waiting form.
func (d Deps) sessionFormCancel(in any) (any, error) {
	req, ok := in.(*contract.SessionFormCancelRequest)
	if !ok {
		return nil, humaBadRequest("invalid form cancel request")
	}

	if err := forms.Cancel(req.SessionID, string(req.FormID), req.Message); err != nil {
		return nil, formAnswerFailure(string(req.FormID), err)
	}

	return &contract.SessionFormCancelResponse{}, nil
}

// formAnswerFailure turns the service's outcome into the contract's error.
//
// A form that was answered, cancelled or withdrawn with its turn is not a fault:
// another client got there first, or the turn ended before the answer arrived.
// Only an id this server never issued is a 404 the caller should hear about.
func formAnswerFailure(formID string, err error) error {
	switch {
	case errors.Is(err, form.ErrSettled):
		return formAlreadySettled(formID)
	case errors.Is(err, form.ErrNotFound):
		return formNotFound(formID)
	default:
		return err
	}
}

// normalizeFormAnswer reads the answer map the client sends.
//
// A single-choice question arrives as a string and a multi-choice one as an
// array, so both are accepted and lifted to one shape. Anything else is dropped
// rather than guessed at.
func normalizeFormAnswer(answer contract.FormAnswer) map[string][]string {
	out := make(map[string][]string, len(answer))
	for key, value := range answer {
		switch typed := value.(type) {
		case string:
			if typed != "" {
				out[key] = []string{typed}
			}
		case []string:
			out[key] = typed
		case []any:
			values := make([]string, 0, len(typed))
			for _, item := range typed {
				if text, ok := item.(string); ok && text != "" {
					values = append(values, text)
				}
			}
			if len(values) > 0 {
				out[key] = values
			}
		}
	}

	return out
}

// formInfos converts the pending forms to the contract's wire shape.
func formInfos(list []form.Form) []contract.FormInfo {
	out := make([]contract.FormInfo, 0, len(list))
	for _, item := range list {
		fields := make(contract.FormFields, 0, len(item.Fields))
		for _, field := range item.Fields {
			fields = append(fields, contractField(field))
		}

		info := contract.FormInfo{
			Fields:    fields,
			ID:        contract.FormID(item.ID),
			SessionID: item.SessionID,
			Title:     item.Title,
		}
		if len(item.Metadata) > 0 {
			metadata := make(contract.FormMetadata, len(item.Metadata))
			for key, value := range item.Metadata {
				metadata[key] = contract.JSONValue{Value: value}
			}
			info.Metadata = &metadata
		}

		out = append(out, info)
	}

	return out
}

// contractField builds the union member for one field.
//
// The single-choice question is a "string" field with options and a multi-choice
// one is a "multiselect": those are the two types the session UI renders as a
// list of choices.
func contractField(field form.Field) contract.FormField {
	options := make([]contract.FormOption, 0, len(field.Options))
	for _, option := range field.Options {
		entry := contract.FormOption{Label: option.Label, Value: option.Label}
		if option.Description != "" {
			description := option.Description
			entry.Description = &description
		}
		options = append(options, entry)
	}

	title := field.Title
	description := field.Description
	custom := field.Custom
	required := true

	if field.Kind == "multiselect" {
		return contract.FormField{Value: contract.FormMultiselectField{
			Custom:      &custom,
			Description: &description,
			Key:         field.Key,
			Options:     options,
			Required:    &required,
			Title:       &title,
			Type:        "multiselect",
		}}
	}

	return contract.FormField{Value: contract.FormStringField{
		Custom:      &custom,
		Description: &description,
		Key:         field.Key,
		Options:     options,
		Required:    &required,
		Title:       &title,
		Type:        "string",
	}}
}
