package contract

import (
	"net/http"

	"github.com/danielgtaylor/huma/v2"
)

// RegisterToolbox mounts toolbox feature toggles (SSH / Redis / MQTT) and
// dynamic Redis connection CRUD operations.
func RegisterToolbox(api huma.API, h Handler) {
	huma.Register(api, ToolboxSettingsGetOp, wrap[ToolboxSettingsGetRequest, ToolboxSettingsResponse]("toolbox.settings.get", h))
	huma.Register(api, ToolboxSettingsUpdateOp, wrap[ToolboxSettingsUpdateRequest, ToolboxSettingsResponse]("toolbox.settings.update", h))

	huma.Register(api, RedisConnectionListOp, wrap[RedisConnectionListRequest, RedisConnectionListResponse]("redis.connection.list", h))
	huma.Register(api, RedisConnectionCreateOp, wrap[RedisConnectionCreateRequest, RedisConnectionCreateResponse]("redis.connection.create", h))
	huma.Register(api, RedisConnectionUpdateOp, wrap[RedisConnectionUpdateRequest, RedisConnectionUpdateResponse]("redis.connection.update", h))
	huma.Register(api, RedisConnectionDeleteOp, wrap[RedisConnectionDeleteRequest, RedisConnectionDeleteResponse]("redis.connection.delete", h))
	huma.Register(api, RedisConnectionTestOp, wrap[RedisConnectionTestRequest, RedisConnectionTestResponse]("redis.connection.test", h))
}

// --- Toolbox settings ---

type ToolboxSettings struct {
	SSH   bool `json:"ssh"`
	Redis bool `json:"redis"`
	MQTT  bool `json:"mqtt"`
}

type ToolboxSettingsGetRequest struct{}

type ToolboxSettingsResponseBody struct {
	Data ToolboxSettings `json:"data"`
}

type ToolboxSettingsResponse struct {
	Body ToolboxSettingsResponseBody
}

var ToolboxSettingsGetOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/toolbox/settings",
	OperationID: "toolbox.settings.get",
	Summary:     "Get enabled toolbox features (SSH, Redis, MQTT)",
	Tags:        []string{"toolbox"},
}

type ToolboxSettingsUpdateRequestBody struct {
	SSH   *bool `json:"ssh,omitempty"`
	Redis *bool `json:"redis,omitempty"`
	MQTT  *bool `json:"mqtt,omitempty"`
}

type ToolboxSettingsUpdateRequest struct {
	Body ToolboxSettingsUpdateRequestBody
}

var ToolboxSettingsUpdateOp = huma.Operation{
	Method:      http.MethodPut,
	Path:        "/api/toolbox/settings",
	OperationID: "toolbox.settings.update",
	Summary:     "Update enabled toolbox features (SSH, Redis, MQTT)",
	Tags:        []string{"toolbox"},
}

// --- Redis connections ---

type RedisConnection struct {
	ID                 string  `json:"id"`
	Name               string  `json:"name"`
	Addr               string  `json:"addr"`
	Username           string  `json:"username"`
	HasPassword        bool    `json:"hasPassword"`
	DB                 int     `json:"db"`
	UseTLS             bool    `json:"useTls"`
	InsecureSkipVerify bool    `json:"insecureSkipVerify"`
	AIPolicy           string  `enum:"readonly,ask-write,allow-all,deny" json:"aiPolicy"`
	Note               string  `json:"note"`
	CreatedAt          float64 `json:"createdAt"`
	UpdatedAt          float64 `json:"updatedAt"`
}

type RedisConnectionUpsertBody struct {
	Name               string `json:"name,omitempty"`
	Addr               string `json:"addr"`
	Username           string `json:"username,omitempty"`
	Password           string `json:"password,omitempty"`
	ClearPassword      bool   `json:"clearPassword,omitempty"`
	DB                 int    `json:"db,omitempty"`
	UseTLS             bool   `json:"useTls,omitempty"`
	InsecureSkipVerify bool   `json:"insecureSkipVerify,omitempty"`
	AIPolicy           string `enum:"readonly,ask-write,allow-all,deny" json:"aiPolicy,omitempty"`
	Note               string `json:"note,omitempty"`
}

type RedisTestResult struct {
	OK            bool    `json:"ok"`
	LatencyMS     float64 `json:"latencyMs"`
	ServerVersion string  `json:"serverVersion,omitempty"`
	Error         string  `json:"error,omitempty"`
}

type RedisConnectionListRequest struct{}

type RedisConnectionListResponseBody struct {
	Data []RedisConnection `json:"data"`
}

type RedisConnectionListResponse struct {
	Body RedisConnectionListResponseBody
}

var RedisConnectionListOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/redis/connections",
	OperationID: "redis.connection.list",
	Summary:     "List configured Redis connections",
	Tags:        []string{"redis"},
}

type RedisConnectionCreateRequest struct {
	Body RedisConnectionUpsertBody
}

type RedisConnectionCreateResponseBody struct {
	Data RedisConnection `json:"data"`
}

type RedisConnectionCreateResponse struct {
	Body RedisConnectionCreateResponseBody
}

var RedisConnectionCreateOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/redis/connections",
	OperationID: "redis.connection.create",
	Summary:     "Create a Redis connection",
	Tags:        []string{"redis"},
}

type RedisConnectionUpdateRequestBody struct {
	Name               *string `json:"name,omitempty"`
	Addr               *string `json:"addr,omitempty"`
	Username           *string `json:"username,omitempty"`
	Password           *string `json:"password,omitempty"`
	ClearPassword      bool    `json:"clearPassword,omitempty"`
	DB                 *int    `json:"db,omitempty"`
	UseTLS             *bool   `json:"useTls,omitempty"`
	InsecureSkipVerify *bool   `json:"insecureSkipVerify,omitempty"`
	AIPolicy           *string `enum:"readonly,ask-write,allow-all,deny" json:"aiPolicy,omitempty"`
	Note               *string `json:"note,omitempty"`
}

type RedisConnectionUpdateRequest struct {
	ID   string `path:"id" required:"true"`
	Body RedisConnectionUpdateRequestBody
}

type RedisConnectionUpdateResponseBody struct {
	Data RedisConnection `json:"data"`
}

type RedisConnectionUpdateResponse struct {
	Body RedisConnectionUpdateResponseBody
}

var RedisConnectionUpdateOp = huma.Operation{
	Method:      http.MethodPatch,
	Path:        "/api/redis/connections/{id}",
	OperationID: "redis.connection.update",
	Summary:     "Update a Redis connection",
	Tags:        []string{"redis"},
}

type RedisConnectionDeleteRequest struct {
	ID string `path:"id" required:"true"`
}

type RedisConnectionDeleteResponse struct{}

var RedisConnectionDeleteOp = huma.Operation{
	Method:      http.MethodDelete,
	Path:        "/api/redis/connections/{id}",
	OperationID: "redis.connection.delete",
	Summary:     "Delete a Redis connection",
	Tags:        []string{"redis"},
}

type RedisConnectionTestRequestBody struct {
	ID                 string `json:"id,omitempty"`
	Name               string `json:"name,omitempty"`
	Addr               string `json:"addr"`
	Username           string `json:"username,omitempty"`
	Password           string `json:"password,omitempty"`
	DB                 int    `json:"db,omitempty"`
	UseTLS             bool   `json:"useTls,omitempty"`
	InsecureSkipVerify bool   `json:"insecureSkipVerify,omitempty"`
}

type RedisConnectionTestRequest struct {
	Body RedisConnectionTestRequestBody
}

type RedisConnectionTestResponseBody struct {
	Data RedisTestResult `json:"data"`
}

type RedisConnectionTestResponse struct {
	Body RedisConnectionTestResponseBody
}

var RedisConnectionTestOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/redis/connections/test",
	OperationID: "redis.connection.test",
	Summary:     "Test connectivity to a Redis server",
	Tags:        []string{"redis"},
}
