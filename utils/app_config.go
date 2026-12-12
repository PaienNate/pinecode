package utils

import (
	"fmt"
	"maps"
	"os"
	"slices"
	"sync/atomic"

	"github.com/knadh/koanf/parsers/yaml"
	"github.com/knadh/koanf/providers/file"
	"github.com/knadh/koanf/providers/structs"
	"github.com/knadh/koanf/v2"
	yamlv3 "gopkg.in/yaml.v3"

	"auth/internal/host/agentconfig"
	"auth/internal/host/config"
	"auth/internal/security/egress"
	"auth/utils/unilog"
)

// currentConfig is the configuration this process loaded, kept so a handler deep
// in the API reads the same values without threading them through every call.
var currentConfig atomic.Pointer[AppConfig]

// Current returns the configuration this process loaded, or the defaults before
// a load has happened, as in a test or a tool that runs without the server.
func Current() *AppConfig {
	if active := currentConfig.Load(); active != nil {
		clone := *active
		clone.Agent.Agents = maps.Clone(active.Agent.Agents)
		clone.Agent.LSP.Disabled = slices.Clone(active.Agent.LSP.Disabled)
		return &clone
	}
	defaults := defaultConfig()

	return &defaults
}

type AppConfig struct {
	Goal config.Goal `json:"goal" yaml:"goal"`
	// Agent is the agent half of the file: tools, models, permissions. It is a
	// separate section so server settings and agent settings never collide.
	Agent agentconfig.Config `json:"agent" yaml:"agent"`

	ServeAt string `json:"serveAt" yaml:"serveAt"`

	// PprofAddr optionally starts a dedicated loopback-only pprof HTTP server
	// (e.g. "127.0.0.1:6060") for local `go tool pprof` capture without auth headers.
	PprofAddr string `json:"pprofAddr" yaml:"pprofAddr"`

	// WorkspaceRoot is the server's default workspace directory when no project
	// is specified; empty means the process working directory. Projects and the
	// folder picker may still open any directory on the host unless
	// PINECODE_FILE_ROOT is explicitly set.
	WorkspaceRoot string `json:"workspaceRoot" yaml:"workspaceRoot"`

	// NoAuth disables the workbench login. This is a single-user coding agent:
	// the default has none, and the listen address is what bounds its reach.
	NoAuth bool `json:"noAuth" yaml:"noAuth"`

	DSN        string `json:"dsn" yaml:"dsn"`
	DBLogLevel int    `json:"dbLogLevel" yaml:"dbLogLevel"`

	ImageSizeLimit int64 `json:"imageSizeLimit" yaml:"imageSizeLimit"`
	RegisterOpen   bool  `json:"registerOpen" yaml:"registerOpen"`

	CorsAllowOrigins string   `json:"corsAllowOrigins" yaml:"corsAllowOrigins"`
	TrustedProxies   []string `json:"trustedProxies" yaml:"trustedProxies"`

	AdminTokens []string `json:"-" yaml:"adminTokens"`

	OpenAPIEnabled bool   `json:"openapiEnabled" yaml:"openapiEnabled"`
	DocsPath       string `json:"docsPath" yaml:"docsPath"`
	APITitle       string `json:"apiTitle" yaml:"apiTitle"`
	APIVersion     string `json:"apiVersion" yaml:"apiVersion"`
	UITitle        string `json:"uiTitle" yaml:"uiTitle"`

	AllowedRedirectHosts []string `json:"allowedRedirectHosts" yaml:"allowedRedirectHosts"`

	UIOverwrite string `json:"uiOverwrite" yaml:"uiOverwrite"`
	AutoMigrate bool   `json:"autoMigrate" yaml:"autoMigrate"`

	Log     unilog.Options `json:"log"     mapstructure:"log"     yaml:"log"`
	Desktop DesktopConfig  `json:"desktop" mapstructure:"desktop" yaml:"desktop"`
	Egress  egress.Config  `json:"egress"  mapstructure:"egress"  yaml:"egress"`
	Captcha CaptchaConfig  `json:"captcha" yaml:"captcha"`
}

// DesktopConfig controls whether tray/local launches open PineCode in a
// standalone Chromium-family application window (`--app`) instead of a normal
// browser tab.
type DesktopConfig struct {
	Enabled bool   `json:"enabled" mapstructure:"enabled" yaml:"enabled"`
	Browser string `json:"browser" mapstructure:"browser" yaml:"browser"`
}

type CaptchaConfig struct {
	Enabled         bool `json:"enabled" yaml:"enabled"`
	LoginEnabled    bool `json:"loginEnabled" yaml:"loginEnabled"`
	RegisterEnabled bool `json:"registerEnabled" yaml:"registerEnabled"`
	Length          int  `json:"length" yaml:"length"`
	Width           int  `json:"width" yaml:"width"`
	Height          int  `json:"height" yaml:"height"`
	ExpireSeconds   int  `json:"expireSeconds" yaml:"expireSeconds"`
}

func getEnv(name, defaultValue string) string {
	value := os.Getenv(name)
	if value == "" {
		return defaultValue
	}
	return value
}

func defaultConfig() AppConfig {
	return AppConfig{
		Agent: agentconfig.Default(), Goal: config.Goal{}.Defaults(),
		Egress:        egress.DefaultConfig(),
		ServeAt:       ":4007",
		WorkspaceRoot: "",
		NoAuth:        true,
		DSN:           "./data/auth.db",
		DBLogLevel:    2,

		ImageSizeLimit: 4096,
		RegisterOpen:   false,

		CorsAllowOrigins: "",
		TrustedProxies:   []string{},
		AdminTokens:      []string{},

		OpenAPIEnabled: false,
		DocsPath:       "/docs",
		APITitle:       "PineCode API",
		APIVersion:     "1.0.0",
		UITitle:        "PineCode",

		AllowedRedirectHosts: []string{},

		UIOverwrite: "",
		AutoMigrate: true,

		Log: unilog.Options{
			Name:         "pinecode",
			EnablePrefix: true,
			Level:        "info",
			Format:       "console",
			Director:     "./data/logs",
			MaxAge:       7,
			LogInConsole: true,
		},

		Captcha: CaptchaConfig{
			Enabled:         false,
			LoginEnabled:    false,
			RegisterEnabled: false,
			Length:          4,
			Width:           240,
			Height:          80,
			ExpireSeconds:   300,
		},
	}
}

func loadConfig(create bool) (*AppConfig, error) {
	configStore := koanf.New(".")

	if err := os.MkdirAll("./data", 0700); err != nil {
		return nil, fmt.Errorf("create data dir failed: %w", err)
	}

	defaults := defaultConfig()
	if err := configStore.Load(structs.Provider(&defaults, "yaml"), nil); err != nil {
		return nil, fmt.Errorf("load default config failed: %w", err)
	}

	provider := file.Provider("./data/config.yaml")
	if err := configStore.Load(provider, yaml.Parser()); err != nil {
		if create && os.IsNotExist(err) {
			fmt.Println("配置文件不存在，创建默认配置: ./data/config.yaml")
			if writeErr := writeConfig(&defaults); writeErr != nil {
				return nil, fmt.Errorf("write default config failed: %w", writeErr)
			}
		} else {
			return nil, fmt.Errorf("read config failed: %w", err)
		}
	}

	config := defaults
	// The key names in the file are the YAML ones, snake_case included
	// ("max_context_tokens"). Without a tag name koanf matches a key against the
	// lowercased Go field name, so a two-word key would be dropped in silence.
	if err := configStore.UnmarshalWithConf("", &config, koanf.UnmarshalConf{Tag: "mapstructure"}); err != nil {
		return nil, fmt.Errorf("unmarshal config failed: %w", err)
	}
	if dsn := getEnv("DSN", ""); dsn != "" {
		config.DSN = dsn
	}
	if dsn := getEnv("DATABASE_URL", ""); dsn != "" {
		config.DSN = dsn
	}
	switch v := os.Getenv("PINECODE_NO_AUTH"); v {
	case "false", "0":
		config.NoAuth = false
	case "true", "1":
		config.NoAuth = true
	}

	return &config, nil
}

func ReadConfig() (*AppConfig, error) {
	cfg, err := loadConfig(true)
	if err != nil {
		return nil, err
	}
	currentConfig.Store(cfg)
	return cfg, nil
}

// ReloadRuntimeConfig applies only settings read dynamically by the agent.
func ReloadRuntimeConfig() error {
	incoming, err := loadConfig(false)
	if err != nil {
		return err
	}
	active := Current()
	// The live MCP pool keeps its startup trust and idle policy.
	incoming.Agent.MCP = active.Agent.MCP
	active.Agent, active.Goal = incoming.Agent, incoming.Goal
	currentConfig.Store(active)
	return nil
}

func WriteConfig(config *AppConfig) error {
	if err := writeConfig(config); err != nil {
		return err
	}
	snapshot := *config
	currentConfig.Store(&snapshot)
	return nil
}

func writeConfig(config *AppConfig) error {
	content, err := yamlv3.Marshal(config)
	if err != nil {
		return err
	}
	temp, err := os.CreateTemp("./data", ".config-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	if _, err = temp.Write(content); err != nil {
		temp.Close()
		return err
	}
	if err = temp.Close(); err != nil {
		return err
	}
	return os.Rename(temp.Name(), "./data/config.yaml")
}
