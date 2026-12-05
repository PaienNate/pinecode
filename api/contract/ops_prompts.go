package contract

import "github.com/danielgtaylor/huma/v2"

type PromptTemplateInfo struct {
	Key     string `json:"key"`
	Default string `json:"default"`
	Source  string `json:"source"`
	Custom  bool   `json:"custom"`
}
type ConfigPromptsListRequest struct{}
type ConfigPromptsListResponseBody struct {
	Data []PromptTemplateInfo `json:"data"`
}
type ConfigPromptsListResponse struct{ Body ConfigPromptsListResponseBody }
type ConfigPromptsSaveRequestBody struct {
	Source *string `json:"source,omitempty" maxLength:"16384"`
	Reset  bool    `json:"reset,omitempty"`
}
type ConfigPromptsSaveRequest struct {
	Key  string `path:"key"`
	Body ConfigPromptsSaveRequestBody
}
type ConfigPromptsSaveResponse struct{ Body PromptTemplateInfo }

func registerPrompts(api huma.API, h Handler) {
	huma.Register(api, huma.Operation{OperationID: "config.prompts.list", Method: "GET", Path: "/api/config/prompts", Tags: []string{"config"}, Summary: "List effective instruction templates"}, wrap[ConfigPromptsListRequest, ConfigPromptsListResponse]("config.prompts.list", h))
	huma.Register(api, huma.Operation{OperationID: "config.prompts.save", Method: "POST", Path: "/api/config/prompts/{key}", Tags: []string{"config"}, Summary: "Save or reset an instruction template"}, wrap[ConfigPromptsSaveRequest, ConfigPromptsSaveResponse]("config.prompts.save", h))
}
