// The prewalk settings surface. Like every ops file here, the shapes are the
// wire contract the TypeScript client is generated from, so a renamed field
// fails silently in the browser.

package contract

import (
	"net/http"

	"github.com/danielgtaylor/huma/v2"
)

// RegisterPrewalk mounts the prewalk settings operations.
func RegisterPrewalk(api huma.API, h Handler) {
	huma.Register(api, huma.Operation{Method: http.MethodGet, Path: "/api/prewalk/settings", OperationID: "prewalk.settings.get", Summary: "Read prewalk settings", Tags: []string{"prewalk"}}, wrap[struct{}, PrewalkSettingsResponse]("prewalk.settings.get", h))
	huma.Register(api, huma.Operation{Method: http.MethodPatch, Path: "/api/prewalk/settings", OperationID: "prewalk.settings.update", Summary: "Update prewalk settings", Tags: []string{"prewalk"}}, wrap[PrewalkUpdateRequest, PrewalkSettingsResponse]("prewalk.settings.update", h))
}

// PrewalkTarget is one candidate hand-off target with the economics the choice
// trades: what it can hold and what it costs.
type PrewalkTarget struct {
	Model        string   `json:"model"`
	ProviderName string   `json:"providerName,omitempty"`
	ModelName    string   `json:"modelName,omitempty"`
	NetTokens    int64    `json:"netTokens"`
	Price        string   `json:"price,omitempty"`
	Estimated    bool     `json:"estimated,omitempty"`
	PriceInput   *float64 `json:"priceInput,omitempty"`
}

type PrewalkSettings struct {
	Enabled           bool    `json:"enabled"`
	From              string  `json:"from"`
	Into              string  `json:"into"`
	Auto              string  `json:"auto" enum:"off,suggest,on,escalate"`
	AutoTarget        string  `json:"autoTarget"`
	Threshold         float64 `json:"threshold"`
	EscalateTimeoutMs int     `json:"escalateTimeoutMs"`
	JudgeURL          string  `json:"judgeURL"`
	JudgeModel        string  `json:"judgeModel"`
	// JudgeKeyConfigured says whether a key is stored. The key itself never
	// travels back, the same way provider credentials do not.
	JudgeKeyConfigured bool `json:"judgeKeyConfigured"`
	JudgeTimeout       int  `json:"judgeTimeout"`
	// Targets is every configured model, so the page can offer a choice and show
	// what each one costs against the session's own model.
	Targets []PrewalkTarget `json:"targets"`
	// Warning names the way the current target is a poor choice. It is advice:
	// moving to a dearer model on purpose is a legitimate setting.
	Warning string `json:"warning,omitempty"`
}

type PrewalkSettingsResponse struct{ Body PrewalkSettings }

type PrewalkUpdateRequest struct {
	Body struct {
		Enabled           *bool    `json:"enabled,omitempty"`
		From              *string  `json:"from,omitempty" maxLength:"200"`
		Into              *string  `json:"into,omitempty" maxLength:"200"`
		Auto              *string  `json:"auto,omitempty" enum:"off,suggest,on,escalate"`
		AutoTarget        *string  `json:"autoTarget,omitempty" maxLength:"200"`
		Threshold         *float64 `json:"threshold,omitempty" minimum:"0.01" maximum:"1"`
		EscalateTimeoutMs *int     `json:"escalateTimeoutMs,omitempty" minimum:"100" maximum:"30000"`
		JudgeURL          *string  `json:"judgeURL,omitempty" maxLength:"2048"`
		JudgeModel        *string  `json:"judgeModel,omitempty" maxLength:"200"`
		JudgeKey          *string  `json:"judgeKey,omitempty" maxLength:"4096"`
		JudgeTimeout      *int     `json:"judgeTimeout,omitempty" minimum:"1" maximum:"120"`
	}
}
