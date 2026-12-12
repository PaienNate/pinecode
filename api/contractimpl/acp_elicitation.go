package contractimpl

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"auth/internal/core/form"
	"auth/internal/llm"
)

// acpElicitationFieldSpec tracks how a JSON Schema property maps to a PineCode
// form.Field and back to the ACP elicitation/create response content.
type acpElicitationFieldSpec struct {
	key          string
	otherKey     string // optional companion "<key>_other" free-form field
	kind         string // string, multiselect, boolean, number, integer, external
	optionValues map[string]struct{}
	labelToValue map[string]string
}

type acpOrderedProp struct {
	key string
	raw json.RawMessage
}

// askACPElicitation bridges a standard ACP elicitation/create request (form or
// URL mode) into PineCode's native form service (SessionQuestionDock for choice
// questions, SessionElicitationDock for general JSON Schema forms or URLs).
func askACPElicitation(
	ctx context.Context,
	sessionID string,
	unattended bool,
	req llm.ElicitationRequest,
) (llm.ElicitationAnswer, error) {
	if unattended {
		return llm.ElicitationAnswer{Action: "cancel"}, nil
	}

	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	if mode == "url" && strings.TrimSpace(req.URL) != "" {
		return askACPURLElicitation(ctx, sessionID, req)
	}

	fields, specs, isQuestionDock := buildACPElicitationForm(req)
	if len(fields) == 0 {
		return llm.ElicitationAnswer{Action: "cancel"}, nil
	}

	title := strings.TrimSpace(req.Message)
	if title == "" {
		title = "Questions"
	}
	meta := map[string]any{"acp": true}
	if isQuestionDock {
		meta["kind"] = "question"
	} else {
		meta["kind"] = "mcp-elicitation"
		if msg := strings.TrimSpace(req.Message); msg != "" {
			meta["message"] = msg
		}
	}

	result := forms.Ask(ctx, form.Form{
		SessionID: sessionID,
		Title:     title,
		Fields:    fields,
		Metadata:  meta,
	})
	if ctx.Err() != nil {
		return llm.ElicitationAnswer{Action: "cancel"}, ctx.Err()
	}
	if result.Cancelled {
		if strings.TrimSpace(result.Message) != "" {
			return llm.ElicitationAnswer{Action: "decline"}, nil
		}
		return llm.ElicitationAnswer{Action: "cancel"}, nil
	}

	content := encodeACPElicitationAnswer(specs, result)
	return llm.ElicitationAnswer{
		Action:  "accept",
		Content: content,
	}, nil
}

func askACPURLElicitation(ctx context.Context, sessionID string, req llm.ElicitationRequest) (llm.ElicitationAnswer, error) {
	title := strings.TrimSpace(req.Message)
	if title == "" {
		title = "External Action Required"
	}
	result := forms.Ask(ctx, form.Form{
		SessionID: sessionID,
		Title:     title,
		Fields: []form.Field{{
			Key:         "url",
			Title:       title,
			Description: req.URL,
			Kind:        "external",
			URL:         req.URL,
		}},
		Metadata: map[string]any{
			"kind":    "mcp-elicitation",
			"message": req.Message,
			"acp":     true,
		},
	})
	if ctx.Err() != nil {
		return llm.ElicitationAnswer{Action: "cancel"}, ctx.Err()
	}
	if result.Cancelled {
		return llm.ElicitationAnswer{Action: "cancel"}, nil
	}
	return llm.ElicitationAnswer{Action: "accept", Content: map[string]any{}}, nil
}

func buildACPElicitationForm(req llm.ElicitationRequest) ([]form.Field, []acpElicitationFieldSpec, bool) {
	props, requiredSet := parseOrderedSchemaProperties(req.RequestedSchema)
	if len(props) == 0 {
		// Fallback: single free-form text prompt if schema has no properties.
		msg := strings.TrimSpace(req.Message)
		if msg == "" {
			return nil, nil, false
		}
		reqTrue := true
		return []form.Field{{
				Key:         "response",
				Title:       msg,
				Description: msg,
				Kind:        "string",
				Custom:      true,
				Required:    &reqTrue,
			}}, []acpElicitationFieldSpec{{
				key:  "response",
				kind: "string",
			}}, true
	}

	// Pre-parse every property so we can detect companion free-form text fields
	// ("<key>_other", "<key>_custom", "<key>Other", "<key>Custom", or standalone
	// "other"/"custom" for single-question forms) and fold them into the parent
	// choice field's Custom input box.
	parsed := make([]acpSchemaProp, len(props))
	byLowerKey := make(map[string]int, len(props))
	choiceCount := 0
	for i, p := range props {
		parsed[i] = parseACPSchemaProp(p.key, p.raw)
		byLowerKey[strings.ToLower(p.key)] = i
		if len(parsed[i].options) > 0 {
			choiceCount++
		}
	}

	absorbed := make(map[string]bool)
	for i := range parsed {
		prop := &parsed[i]
		if len(prop.options) == 0 {
			continue
		}
		lowerKey := strings.ToLower(prop.key)
		candidates := []string{
			lowerKey + "_other",
			lowerKey + "_custom",
			lowerKey + "other",
			lowerKey + "custom",
		}
		if choiceCount == 1 {
			candidates = append(candidates, "other", "custom")
		}
		for _, cand := range candidates {
			otherIdx, ok := byLowerKey[cand]
			if !ok || otherIdx == i {
				continue
			}
			other := parsed[otherIdx]
			if absorbed[other.key] {
				continue
			}
			if other.kind == "string" && len(other.options) == 0 {
				prop.otherKey = other.key
				prop.custom = true
				absorbed[other.key] = true
				break
			}
		}
	}

	fields := make([]form.Field, 0, len(parsed))
	specs := make([]acpElicitationFieldSpec, 0, len(parsed))
	allQuestionCompatible := true

	visible := make([]acpSchemaProp, 0, len(parsed))
	for _, prop := range parsed {
		if !absorbed[prop.key] {
			visible = append(visible, prop)
		}
	}
	sortAskQuestionProps(visible)

	for _, prop := range visible {
		isReq := requiredSet[prop.key]
		if len(requiredSet) == 0 && prop.kind != "boolean" {
			// When a choice schema omits "required" (e.g. ask_question), treat
			// each question as answerable unless skipped.
			isReq = prop.otherKey == "" && len(prop.options) == 0
		}
		reqCopy := isReq

		title := prop.title
		if title == "" {
			title = prop.key
		}
		desc := prop.description
		if desc == "" {
			desc = title
		}
		if prop.format != "" || (prop.kind != "string" && prop.kind != "multiselect") {
			allQuestionCompatible = false
		}

		// For question dock fields, Header is short (title) and Question is
		// Description. Avoid repeating the exact same text in both slots.
		header := title
		question := desc
		if desc == title {
			if len(parsed)-len(absorbed) > 1 {
				header = fmt.Sprintf("Q%d", len(fields)+1)
			} else {
				header = ""
			}
		}

		f := form.Field{
			Key:         prop.key,
			Title:       header,
			Description: question,
			Kind:        prop.kind,
			Options:     prop.options,
			Custom:      prop.custom || (prop.kind == "string" && len(prop.options) == 0),
			Required:    &reqCopy,
			Format:      prop.format,
			Default:     prop.defaultVal,
		}
		fields = append(fields, f)

		optVals := make(map[string]struct{}, len(prop.options))
		labelToVal := make(map[string]string, len(prop.options))
		for _, opt := range prop.options {
			val := opt.Value
			if val == "" {
				val = opt.Label
			}
			optVals[val] = struct{}{}
			if opt.Label != "" {
				labelToVal[opt.Label] = val
			}
		}
		specs = append(specs, acpElicitationFieldSpec{
			key:          prop.key,
			otherKey:     prop.otherKey,
			kind:         prop.kind,
			optionValues: optVals,
			labelToValue: labelToVal,
		})
	}

	return fields, specs, allQuestionCompatible
}

type acpSchemaProp struct {
	key         string
	kind        string
	title       string
	description string
	format      string
	defaultVal  any
	options     []form.Option
	custom      bool
	otherKey    string
}

func parseACPSchemaProp(key string, raw json.RawMessage) acpSchemaProp {
	out := acpSchemaProp{key: key, kind: "string"}
	var schema struct {
		Type        string            `json:"type"`
		Title       string            `json:"title"`
		Description string            `json:"description"`
		Format      string            `json:"format"`
		Default     any               `json:"default"`
		Custom      bool              `json:"custom"`
		XCustom     bool              `json:"x-custom"`
		AllowCustom bool              `json:"allowCustom"`
		Enum        []any             `json:"enum"`
		EnumNames   []string          `json:"enumNames"`
		OneOf       []acpSchemaChoice `json:"oneOf"`
		AnyOf       []acpSchemaChoice `json:"anyOf"`
		Items       *struct {
			Type      string            `json:"type"`
			Enum      []any             `json:"enum"`
			EnumNames []string          `json:"enumNames"`
			OneOf     []acpSchemaChoice `json:"oneOf"`
			AnyOf     []acpSchemaChoice `json:"anyOf"`
		} `json:"items"`
	}
	if err := json.Unmarshal(raw, &schema); err != nil {
		return out
	}

	out.title = strings.TrimSpace(schema.Title)
	out.description = strings.TrimSpace(schema.Description)
	out.format = strings.TrimSpace(schema.Format)
	out.defaultVal = schema.Default
	out.custom = schema.Custom || schema.XCustom || schema.AllowCustom

	switch strings.ToLower(strings.TrimSpace(schema.Type)) {
	case "boolean":
		out.kind = "boolean"
	case "number":
		out.kind = "number"
	case "integer":
		out.kind = "integer"
	case "array":
		out.kind = "multiselect"
		if schema.Items != nil {
			opts, allowCustom := extractSchemaOptions(schema.Items.OneOf, schema.Items.AnyOf, schema.Items.Enum, schema.Items.EnumNames)
			out.options = opts
			if allowCustom {
				out.custom = true
			}
		}
	default:
		out.kind = "string"
		opts, allowCustom := extractSchemaOptions(schema.OneOf, schema.AnyOf, schema.Enum, schema.EnumNames)
		out.options = opts
		if allowCustom {
			out.custom = true
		}
	}
	return out
}

type acpSchemaChoice struct {
	Type        string   `json:"type"`
	Const       any      `json:"const"`
	Enum        []any    `json:"enum"`
	EnumNames   []string `json:"enumNames"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
}

func extractSchemaOptions(oneOf, anyOf []acpSchemaChoice, enum []any, enumNames []string) ([]form.Option, bool) {
	choices := oneOf
	if len(choices) == 0 {
		choices = anyOf
	}
	allowCustom := false
	if len(choices) > 0 {
		out := make([]form.Option, 0, len(choices))
		for _, c := range choices {
			if c.Const == nil && len(c.Enum) == 0 {
				if strings.EqualFold(strings.TrimSpace(c.Type), "string") {
					allowCustom = true
				}
				continue
			}
			if len(c.Enum) > 0 {
				for i, v := range c.Enum {
					val := schemaScalarString(v)
					if val == "" {
						continue
					}
					label := val
					if i < len(c.EnumNames) && strings.TrimSpace(c.EnumNames[i]) != "" {
						label = strings.TrimSpace(c.EnumNames[i])
					}
					out = append(out, form.Option{Value: val, Label: label})
				}
				continue
			}
			val := schemaScalarString(c.Const)
			label := strings.TrimSpace(c.Title)
			if label == "" {
				label = val
			}
			if val == "" && label == "" {
				continue
			}
			if val == "" {
				val = label
			}
			out = append(out, form.Option{
				Value:       val,
				Label:       label,
				Description: strings.TrimSpace(c.Description),
			})
		}
		return out, allowCustom
	}
	if len(enum) > 0 {
		out := make([]form.Option, 0, len(enum))
		for i, v := range enum {
			val := schemaScalarString(v)
			if val == "" {
				continue
			}
			label := val
			if i < len(enumNames) && strings.TrimSpace(enumNames[i]) != "" {
				label = strings.TrimSpace(enumNames[i])
			}
			out = append(out, form.Option{Value: val, Label: label})
		}
		return out, false
	}
	return nil, false
}

func schemaScalarString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		if x == math.Trunc(x) {
			return strconv.FormatInt(int64(x), 10)
		}
		return strconv.FormatFloat(x, 'f', -1, 64)
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case bool:
		return strconv.FormatBool(x)
	default:
		return ""
	}
}

func encodeACPElicitationAnswer(specs []acpElicitationFieldSpec, result form.Result) map[string]any {
	content := make(map[string]any, len(specs))
	for _, spec := range specs {
		switch spec.kind {
		case "boolean":
			if v, ok := result.RawAnswer[spec.key]; ok {
				if b, ok := v.(bool); ok {
					content[spec.key] = b
					continue
				}
			}
			if vals := result.Answer[spec.key]; len(vals) > 0 {
				if b, err := strconv.ParseBool(vals[0]); err == nil {
					content[spec.key] = b
				}
			}
		case "number", "integer":
			if v, ok := result.RawAnswer[spec.key]; ok {
				switch n := v.(type) {
				case float64:
					if spec.kind == "integer" {
						content[spec.key] = int64(math.Round(n))
					} else {
						content[spec.key] = n
					}
					continue
				case int:
					content[spec.key] = n
					continue
				case int64:
					content[spec.key] = n
					continue
				}
			}
			if vals := result.Answer[spec.key]; len(vals) > 0 {
				if spec.kind == "integer" {
					if n, err := strconv.ParseInt(strings.TrimSpace(vals[0]), 10, 64); err == nil {
						content[spec.key] = n
					}
				} else {
					if n, err := strconv.ParseFloat(strings.TrimSpace(vals[0]), 64); err == nil {
						content[spec.key] = n
					}
				}
			}
		case "multiselect":
			vals := result.Answer[spec.key]
			if len(vals) == 0 {
				if list, ok := result.RawAnswer[spec.key].([]string); ok {
					vals = list
				}
			}
			if len(vals) == 0 {
				continue
			}
			var selected []string
			var custom []string
			for _, v := range vals {
				if _, ok := spec.optionValues[v]; ok {
					selected = append(selected, v)
				} else if mapped, ok := spec.labelToValue[v]; ok {
					selected = append(selected, mapped)
				} else if spec.otherKey != "" {
					custom = append(custom, v)
				} else {
					selected = append(selected, v)
				}
			}
			if len(selected) > 0 {
				content[spec.key] = selected
			}
			if len(custom) > 0 && spec.otherKey != "" {
				content[spec.otherKey] = strings.Join(custom, ", ")
			}
		default:
			vals := result.Answer[spec.key]
			if len(vals) == 0 {
				if s, ok := result.RawAnswer[spec.key].(string); ok && s != "" {
					vals = []string{s}
				}
			}
			if len(vals) == 0 {
				continue
			}
			v := vals[0]
			if len(spec.optionValues) > 0 {
				if _, ok := spec.optionValues[v]; ok {
					content[spec.key] = v
				} else if mapped, ok := spec.labelToValue[v]; ok {
					content[spec.key] = mapped
				} else if spec.otherKey != "" {
					content[spec.otherKey] = v
				} else {
					content[spec.key] = v
				}
			} else {
				content[spec.key] = v
			}
		}
	}
	return content
}

// parseOrderedSchemaProperties extracts JSON Schema object properties in wire
// key order so multi-question forms preserve q1, q2, q3... ordering.
func parseOrderedSchemaProperties(raw []byte) ([]acpOrderedProp, map[string]bool) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, nil
	}
	var env struct {
		Properties json.RawMessage `json:"properties"`
		Required   []string        `json:"required"`
	}
	if err := json.Unmarshal(raw, &env); err != nil || len(env.Properties) == 0 {
		return nil, nil
	}
	reqSet := make(map[string]bool, len(env.Required))
	for _, r := range env.Required {
		reqSet[r] = true
	}

	dec := json.NewDecoder(bytes.NewReader(env.Properties))
	tok, err := dec.Token()
	if err != nil {
		return nil, reqSet
	}
	delim, ok := tok.(json.Delim)
	if !ok || delim != '{' {
		return nil, reqSet
	}
	var props []acpOrderedProp
	for dec.More() {
		kTok, err := dec.Token()
		if err != nil {
			break
		}
		key, ok := kTok.(string)
		if !ok {
			break
		}
		var val json.RawMessage
		if err := dec.Decode(&val); err != nil {
			if err == io.EOF {
				break
			}
			break
		}
		props = append(props, acpOrderedProp{key: key, raw: val})
	}
	return props, reqSet
}

var askQuestionKeyPattern = regexp.MustCompile(`^q(\d+)$`)

// sortAskQuestionProps sorts numbered ask_question fields (q1, q2, ..., q10)
// numerically instead of lexically when every visible property follows `q<N>`.
func sortAskQuestionProps(props []acpSchemaProp) {
	if len(props) < 2 {
		return
	}
	nums := make([]int, len(props))
	for i, p := range props {
		m := askQuestionKeyPattern.FindStringSubmatch(p.key)
		if len(m) != 2 {
			return
		}
		n, err := strconv.Atoi(m[1])
		if err != nil {
			return
		}
		nums[i] = n
	}
	type indexed struct {
		prop acpSchemaProp
		num  int
	}
	items := make([]indexed, len(props))
	for i := range props {
		items[i] = indexed{prop: props[i], num: nums[i]}
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].num < items[j].num })
	for i := range items {
		props[i] = items[i].prop
	}
}
