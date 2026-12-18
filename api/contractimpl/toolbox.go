package contractimpl

import (
	"context"
	"errors"
	"log/slog"
	"strings"

	"github.com/PaienNate/pineagent/redact"

	"auth/api/contract"
	"auth/internal/host/servetray"
	"auth/internal/host/version"
	"auth/internal/workspace/mqttbox"
	"auth/internal/workspace/redisbox"
	"auth/model"
	"auth/utils"
)

func newRedisManager(d Deps) *redisbox.Manager {
	wdb, _ := d.db()
	rdb, _ := d.rdb()
	store := model.NewRedisStore(wdb, rdb)
	mgr, err := redisbox.NewManager(
		store,
		redisbox.WithPrefix("/redisui"),
		redisbox.WithVersion(version.Short()),
		redisbox.WithSecretSync(func(secrets []string) {
			redact.Default().SetSource("redis", secretEntries("REDIS_PASS", secrets))
		}),
	)
	if err != nil {
		slog.Default().Warn("初始化内置 Redis 管理器失败", "error", err)
		return nil
	}
	return mgr
}

func newMQTTManager() *mqttbox.Manager {
	mgr, err := mqttbox.NewManager(
		mqttbox.WithPrefix("/mqttui"),
		mqttbox.WithDataDir("./data/mqttui"),
		mqttbox.WithVersion(version.Short()),
		mqttbox.WithSecretSync(func(secrets []string) {
			redact.Default().SetSource("mqtt", secretEntries("MQTT_PASS", secrets))
		}),
	)
	if err != nil {
		slog.Default().Warn("初始化内置 MQTT 管理器失败", "error", err)
		return nil
	}
	return mgr
}

func secretEntries(prefix string, values []string) []redact.SecretEntry {
	entries := make([]redact.SecretEntry, 0, len(values))
	for _, v := range values {
		if len(v) >= 6 {
			entries = append(entries, redact.SecretEntry{Name: prefix, Value: v})
		}
	}
	return entries
}

func (d Deps) toolboxSettingsGet() (any, error) {
	tb := utils.Current().Agent.Toolbox
	return &contract.ToolboxSettingsResponse{
		Body: contract.ToolboxSettingsResponseBody{
			Data: contract.ToolboxSettings{
				SSH:   tb.SSHEnabled(),
				Redis: tb.RedisEnabled(),
				MQTT:  tb.MQTTEnabled(),
			},
		},
	}, nil
}

func (d Deps) toolboxSettingsUpdate(req *contract.ToolboxSettingsUpdateRequest) (any, error) {
	if req == nil {
		return nil, humaBadRequest("invalid toolbox settings payload")
	}
	cfg := utils.Current()
	changed := false
	if req.Body.SSH != nil {
		val := *req.Body.SSH
		cfg.Agent.Toolbox.SSH = &val
		changed = true
	}
	if req.Body.Redis != nil {
		cfg.Agent.Toolbox.Redis = *req.Body.Redis
		changed = true
	}
	if req.Body.MQTT != nil {
		cfg.Agent.Toolbox.MQTT = *req.Body.MQTT
		changed = true
	}
	if changed {
		if err := utils.WriteConfig(cfg); err != nil {
			return nil, err
		}
		servetray.SyncToolbox(servetray.ToolboxState{
			SSH:   cfg.Agent.Toolbox.SSHEnabled(),
			Redis: cfg.Agent.Toolbox.RedisEnabled(),
			MQTT:  cfg.Agent.Toolbox.MQTTEnabled(),
		})
		contract.PublishTypedEvent("config.updated", map[string]any{})
	}
	return d.toolboxSettingsGet()
}

func (d Deps) redisConnectionList(ctx context.Context) (any, error) {
	if d.Redis == nil {
		return &contract.RedisConnectionListResponse{
			Body: contract.RedisConnectionListResponseBody{Data: []contract.RedisConnection{}},
		}, nil
	}
	list, err := d.Redis.List(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]contract.RedisConnection, 0, len(list))
	for _, c := range list {
		out = append(out, redisConnToContract(c))
	}
	return &contract.RedisConnectionListResponse{
		Body: contract.RedisConnectionListResponseBody{Data: out},
	}, nil
}

func (d Deps) redisConnectionCreate(ctx context.Context, req *contract.RedisConnectionCreateRequest) (any, error) {
	if d.Redis == nil {
		return nil, humaBadRequest("redis workspace is not initialized")
	}
	if req == nil {
		return nil, humaBadRequest("invalid redis connection payload")
	}
	created, err := d.Redis.Create(ctx, redisbox.Connection{
		Name:               req.Body.Name,
		Addr:               req.Body.Addr,
		Username:           req.Body.Username,
		Password:           req.Body.Password,
		DB:                 req.Body.DB,
		UseTLS:             req.Body.UseTLS,
		InsecureSkipVerify: req.Body.InsecureSkipVerify,
		AIPolicy:           redisbox.NormalizeAIPolicy(req.Body.AIPolicy),
		Note:               req.Body.Note,
	})
	if err != nil {
		return nil, mapRedisError(err)
	}
	return &contract.RedisConnectionCreateResponse{
		Body: contract.RedisConnectionCreateResponseBody{Data: redisConnToContract(created)},
	}, nil
}

func (d Deps) redisConnectionUpdate(ctx context.Context, req *contract.RedisConnectionUpdateRequest) (any, error) {
	if d.Redis == nil {
		return nil, humaBadRequest("redis workspace is not initialized")
	}
	if req == nil || strings.TrimSpace(req.ID) == "" {
		return nil, humaBadRequest("connection id is required")
	}
	patch := redisbox.UpdatePatch{
		Name:               req.Body.Name,
		Addr:               req.Body.Addr,
		Username:           req.Body.Username,
		Password:           req.Body.Password,
		ClearPassword:      req.Body.ClearPassword,
		DB:                 req.Body.DB,
		UseTLS:             req.Body.UseTLS,
		InsecureSkipVerify: req.Body.InsecureSkipVerify,
		Note:               req.Body.Note,
	}
	if req.Body.AIPolicy != nil {
		p := redisbox.NormalizeAIPolicy(*req.Body.AIPolicy)
		patch.AIPolicy = &p
	}
	updated, err := d.Redis.Update(ctx, req.ID, patch)
	if err != nil {
		return nil, mapRedisError(err)
	}
	return &contract.RedisConnectionUpdateResponse{
		Body: contract.RedisConnectionUpdateResponseBody{Data: redisConnToContract(updated)},
	}, nil
}

func (d Deps) redisConnectionDelete(ctx context.Context, req *contract.RedisConnectionDeleteRequest) (any, error) {
	if d.Redis == nil {
		return nil, humaBadRequest("redis workspace is not initialized")
	}
	if req == nil || strings.TrimSpace(req.ID) == "" {
		return nil, humaBadRequest("connection id is required")
	}
	if err := d.Redis.Delete(ctx, req.ID); err != nil {
		return nil, mapRedisError(err)
	}
	return &contract.RedisConnectionDeleteResponse{}, nil
}

func (d Deps) redisConnectionTest(ctx context.Context, req *contract.RedisConnectionTestRequest) (any, error) {
	if d.Redis == nil {
		return nil, humaBadRequest("redis workspace is not initialized")
	}
	if req == nil {
		return nil, humaBadRequest("invalid redis test payload")
	}
	latency, ver, err := d.Redis.Test(ctx, req.Body.ID, redisbox.Connection{
		Name:               req.Body.Name,
		Addr:               req.Body.Addr,
		Username:           req.Body.Username,
		Password:           req.Body.Password,
		DB:                 req.Body.DB,
		UseTLS:             req.Body.UseTLS,
		InsecureSkipVerify: req.Body.InsecureSkipVerify,
	})
	if err != nil {
		// Probe endpoint returns structured connectivity failures in the response body (OK=false).
		return &contract.RedisConnectionTestResponse{ //nolint:nilerr // structured probe error returned to UI
			Body: contract.RedisConnectionTestResponseBody{
				Data: contract.RedisTestResult{
					OK:    false,
					Error: err.Error(),
				},
			},
		}, nil
	}
	return &contract.RedisConnectionTestResponse{
		Body: contract.RedisConnectionTestResponseBody{
			Data: contract.RedisTestResult{
				OK:            true,
				LatencyMS:     float64(latency),
				ServerVersion: ver,
			},
		},
	}, nil
}

func redisConnToContract(c redisbox.ConnectionView) contract.RedisConnection {
	return contract.RedisConnection{
		ID:                 c.ID,
		Name:               c.Name,
		Addr:               c.Addr,
		Username:           c.Username,
		HasPassword:        c.HasPassword,
		DB:                 c.DB,
		UseTLS:             c.UseTLS,
		InsecureSkipVerify: c.InsecureSkipVerify,
		AIPolicy:           string(c.AIPolicy),
		Note:               c.Note,
		CreatedAt:          float64(c.CreatedAt),
		UpdatedAt:          float64(c.UpdatedAt),
	}
}

func mapRedisError(err error) error {
	if errors.Is(err, redisbox.ErrNotFound) {
		return humaNotFound(err.Error())
	}
	if errors.Is(err, redisbox.ErrInvalidInput) {
		return humaBadRequest(err.Error())
	}
	return err
}
