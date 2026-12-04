package tooling

// Definition is the schema a tool exposes to the model.
//
// It is the wire shape every provider adapter reads: a name, a description, and
// a JSON Schema object for the arguments.
type Definition struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	// InputSchema is the JSON Schema the model's arguments are validated against.
	InputSchema any `json:"input_schema"`
}
