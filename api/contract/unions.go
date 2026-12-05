// Code in this file gives the contract's union types a schema huma can serve.
//
// Each union passes its payload through untouched on the wire; what it adds is
// the OpenAPI shape: a oneOf naming every branch. That shape is what lets the
// generated TypeScript client narrow on the discriminator instead of treating
// the payload as unknown.
package contract

import (
	"encoding/json"
	"reflect"

	"github.com/danielgtaylor/huma/v2"
)

const schemaPrefix = "#/components/schemas/"

// namedUnion publishes a union as its own component and refers to it by name.
//
// The branches are registered first, so the references the union makes always
// resolve. Publishing the union itself under a name (rather than inlining it at
// every use site) is what keeps names like SessionMessageInfo importable on the
// TypeScript side.
func namedUnion(r huma.Registry, name string, branches ...reflect.Type) *huma.Schema {
	refs := make([]*huma.Schema, len(branches))
	for i, t := range branches {
		refs[i] = r.Schema(t, true, "")
	}
	r.Map()[name] = &huma.Schema{OneOf: refs}
	return &huma.Schema{Ref: schemaPrefix + name}
}

func (McpStatus) Schema(r huma.Registry) *huma.Schema {
	return namedUnion(r, "McpStatus", reflect.TypeOf(McpStatusPending{}), reflect.TypeOf(McpStatusConnected{}), reflect.TypeOf(McpStatusDisabled{}), reflect.TypeOf(McpStatusFailed{}), reflect.TypeOf(McpStatusNeedsAuth{}))
}

func (u McpStatus) MarshalJSON() ([]byte, error)  { return json.Marshal(u.Value) }
func (u *McpStatus) UnmarshalJSON(b []byte) error { return json.Unmarshal(b, &u.Value) }

func (JSONValue) Schema(r huma.Registry) *huma.Schema {
	// Every JSON shape a loose record can hold. Naming the branches is what gives
	// the generated record an index signature; with a bare `{}` the generator
	// drops it and nothing can read a key from the record.
	return &huma.Schema{OneOf: []*huma.Schema{
		{Type: "null"},
		{Type: "string"},
		{Type: "number"},
		{Type: "boolean"},
		{Type: "array", Items: &huma.Schema{}},
		{Type: "object", AdditionalProperties: &huma.Schema{}},
	}}
}

func (u JSONValue) MarshalJSON() ([]byte, error)  { return json.Marshal(u.Value) }
func (u *JSONValue) UnmarshalJSON(b []byte) error { return json.Unmarshal(b, &u.Value) }

func (ConfigEntry) Schema(r huma.Registry) *huma.Schema {
	return namedUnion(r, "ConfigEntry", reflect.TypeOf(ConfigDocumentEncoded{}), reflect.TypeOf(ConfigDirectoryEncoded{}))
}

func (SessionMessageToolState) Schema(r huma.Registry) *huma.Schema {
	return namedUnion(r, "SessionMessageToolState", reflect.TypeOf(SessionMessageToolStateStreaming{}), reflect.TypeOf(SessionMessageToolStateRunning{}), reflect.TypeOf(SessionMessageToolStateCompleted{}), reflect.TypeOf(SessionMessageToolStateError{}))
}

func (u SessionMessageToolState) MarshalJSON() ([]byte, error)  { return json.Marshal(u.Value) }
func (u *SessionMessageToolState) UnmarshalJSON(b []byte) error { return json.Unmarshal(b, &u.Value) }

func (u ConfigEntry) MarshalJSON() ([]byte, error)  { return json.Marshal(u.Value) }
func (u *ConfigEntry) UnmarshalJSON(b []byte) error { return json.Unmarshal(b, &u.Value) }

func (ConnectionInfo) Schema(r huma.Registry) *huma.Schema {
	return namedUnion(r, "ConnectionInfo", reflect.TypeOf(ConnectionCredentialInfo{}), reflect.TypeOf(ConnectionEnvInfo{}))
}

func (u ConnectionInfo) MarshalJSON() ([]byte, error)  { return json.Marshal(u.Value) }
func (u *ConnectionInfo) UnmarshalJSON(b []byte) error { return json.Unmarshal(b, &u.Value) }

func (FormField) Schema(r huma.Registry) *huma.Schema {
	return namedUnion(r, "FormField", reflect.TypeOf(FormStringField{}), reflect.TypeOf(FormNumberField{}), reflect.TypeOf(FormIntegerField{}), reflect.TypeOf(FormBooleanField{}), reflect.TypeOf(FormMultiselectField{}), reflect.TypeOf(FormExternalField{}))
}

func (u FormField) MarshalJSON() ([]byte, error)  { return json.Marshal(u.Value) }
func (u *FormField) UnmarshalJSON(b []byte) error { return json.Unmarshal(b, &u.Value) }

func (FormField1) Schema(r huma.Registry) *huma.Schema {
	return namedUnion(r, "FormField1", reflect.TypeOf(FormStringField1{}), reflect.TypeOf(FormNumberField1{}), reflect.TypeOf(FormIntegerField1{}), reflect.TypeOf(FormBooleanField1{}), reflect.TypeOf(FormMultiselectField1{}), reflect.TypeOf(FormExternalField{}))
}

func (u FormField1) MarshalJSON() ([]byte, error)  { return json.Marshal(u.Value) }
func (u *FormField1) UnmarshalJSON(b []byte) error { return json.Unmarshal(b, &u.Value) }

func (IntegrationMethod) Schema(r huma.Registry) *huma.Schema {
	return namedUnion(r, "IntegrationMethod", reflect.TypeOf(IntegrationOAuthMethod{}), reflect.TypeOf(IntegrationCommandMethod{}), reflect.TypeOf(IntegrationKeyMethod{}), reflect.TypeOf(IntegrationExternalMethod{}), reflect.TypeOf(IntegrationEnvMethod{}))
}

func (u IntegrationMethod) MarshalJSON() ([]byte, error)  { return json.Marshal(u.Value) }
func (u *IntegrationMethod) UnmarshalJSON(b []byte) error { return json.Unmarshal(b, &u.Value) }

func (JobInfo) Schema(r huma.Registry) *huma.Schema {
	return namedUnion(r, "JobInfo", reflect.TypeOf(JobShell{}), reflect.TypeOf(JobSubagent{}), reflect.TypeOf(JobImage{}), reflect.TypeOf(JobVideo{}), reflect.TypeOf(JobCodeMode{}))
}

func (u JobInfo) MarshalJSON() ([]byte, error)  { return json.Marshal(u.Value) }
func (u *JobInfo) UnmarshalJSON(b []byte) error { return json.Unmarshal(b, &u.Value) }

func (ReferenceSource) Schema(r huma.Registry) *huma.Schema {
	return namedUnion(r, "ReferenceSource", reflect.TypeOf(ReferenceLocalSource{}), reflect.TypeOf(ReferenceGitSource{}))
}

func (u ReferenceSource) MarshalJSON() ([]byte, error)  { return json.Marshal(u.Value) }
func (u *ReferenceSource) UnmarshalJSON(b []byte) error { return json.Unmarshal(b, &u.Value) }

func (SessionInboxInfo) Schema(r huma.Registry) *huma.Schema {
	return namedUnion(r, "SessionInboxInfo", reflect.TypeOf(SessionInboxUser{}), reflect.TypeOf(SessionInboxSynthetic{}), reflect.TypeOf(SessionInboxCompaction{}), reflect.TypeOf(SessionInboxMove{}))
}

func (u SessionInboxInfo) MarshalJSON() ([]byte, error)  { return json.Marshal(u.Value) }
func (u *SessionInboxInfo) UnmarshalJSON(b []byte) error { return json.Unmarshal(b, &u.Value) }

func (SessionMessageCompaction) Schema(r huma.Registry) *huma.Schema {
	return namedUnion(r, "SessionMessageCompaction", reflect.TypeOf(SessionMessageCompactionRunning{}), reflect.TypeOf(SessionMessageCompactionCompleted{}), reflect.TypeOf(SessionMessageCompactionFailed{}))
}

func (u SessionMessageCompaction) MarshalJSON() ([]byte, error)  { return json.Marshal(u.Value) }
func (u *SessionMessageCompaction) UnmarshalJSON(b []byte) error { return json.Unmarshal(b, &u.Value) }

func (SessionMessageInfo) Schema(r huma.Registry) *huma.Schema {
	return namedUnion(r, "SessionMessageInfo", reflect.TypeOf(SessionMessageAgentSelected{}), reflect.TypeOf(SessionMessageModelSelected{}), reflect.TypeOf(SessionMessageLocationSwitched{}), reflect.TypeOf(SessionMessageUser{}), reflect.TypeOf(SessionMessageSynthetic{}), reflect.TypeOf(SessionMessageSystem{}), reflect.TypeOf(SessionMessageSkill{}), reflect.TypeOf(SessionMessageShell{}), reflect.TypeOf(SessionMessageAssistant{}), reflect.TypeOf(SessionMessageCompaction{}), reflect.TypeOf(SessionMessageIdle{}))
}

func (u SessionMessageInfo) MarshalJSON() ([]byte, error)  { return json.Marshal(u.Value) }
func (u *SessionMessageInfo) UnmarshalJSON(b []byte) error { return json.Unmarshal(b, &u.Value) }

func (ToolContent) Schema(r huma.Registry) *huma.Schema {
	return namedUnion(r, "ToolContent", reflect.TypeOf(ToolTextContent{}), reflect.TypeOf(ToolFileContent{}))
}

func (u ToolContent) MarshalJSON() ([]byte, error)  { return json.Marshal(u.Value) }
func (u *ToolContent) UnmarshalJSON(b []byte) error { return json.Unmarshal(b, &u.Value) }

func (V2Event) Schema(r huma.Registry) *huma.Schema {
	return namedUnion(r, "V2Event", reflect.TypeOf(AgentUpdated{}), reflect.TypeOf(SessionCreated{}), reflect.TypeOf(SessionAgentSelected{}), reflect.TypeOf(SessionModelSelected{}), reflect.TypeOf(SessionMoved{}), reflect.TypeOf(SessionRenamed{}), reflect.TypeOf(SessionArchived{}), reflect.TypeOf(SessionUnarchived{}), reflect.TypeOf(SessionDeleted{}), reflect.TypeOf(SessionInboxDelivered{}), reflect.TypeOf(SessionInboxEnqueued{}), reflect.TypeOf(SessionInboxCancelled{}), reflect.TypeOf(SessionInboxDeliveryChanged{}), reflect.TypeOf(SessionExecutionStarted{}), reflect.TypeOf(SessionExecutionSucceeded{}), reflect.TypeOf(SessionExecutionFailed{}), reflect.TypeOf(SessionExecutionInterrupted{}), reflect.TypeOf(SessionSynthetic{}), reflect.TypeOf(SessionStepStarted{}), reflect.TypeOf(SessionStepEnded{}), reflect.TypeOf(SessionStepFailed{}), reflect.TypeOf(SessionRevertStaged{}), reflect.TypeOf(SessionRevertCleared{}), reflect.TypeOf(SessionRevertCommitted{}), reflect.TypeOf(FilesystemChanged{}), reflect.TypeOf(PermissionAsked{}), reflect.TypeOf(PermissionReplied{}), reflect.TypeOf(ProjectUpdated{}), reflect.TypeOf(WorktreeUpdated{}), reflect.TypeOf(ConfigUpdated{}), reflect.TypeOf(SkillUpdated{}), reflect.TypeOf(ExperimentalJobUpdated{}), reflect.TypeOf(FormCreated{}), reflect.TypeOf(FormReplied{}), reflect.TypeOf(FormCancelled{}), reflect.TypeOf(V2EventServerConnected{}))
}

func (u V2Event) MarshalJSON() ([]byte, error)  { return json.Marshal(u.Value) }
func (u *V2Event) UnmarshalJSON(b []byte) error { return json.Unmarshal(b, &u.Value) }

func (SessionMessageAssistantContent) Schema(r huma.Registry) *huma.Schema {
	return namedUnion(r, "SessionMessageAssistantContent", reflect.TypeOf(SessionMessageAssistantText{}), reflect.TypeOf(SessionMessageAssistantReasoning{}), reflect.TypeOf(SessionMessageAssistantTool{}))
}

func (u SessionMessageAssistantContent) MarshalJSON() ([]byte, error) { return json.Marshal(u.Value) }
func (u *SessionMessageAssistantContent) UnmarshalJSON(b []byte) error {
	return json.Unmarshal(b, &u.Value)
}
