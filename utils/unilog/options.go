package unilog

import (
	"errors"
	"fmt"
	"strings"

	"go.uber.org/zap/zapcore"
)

const (
	consoleFormat = "console"
	jsonFormat    = "json"

	defaultName      = "app"
	defaultDirector  = "log"
	defaultLevel     = "info"
	defaultTimeStamp = "2006/01/02 - 15:04:05.000"
)

type Options struct {
	Name              string `json:"name"               mapstructure:"name"               yaml:"name"`
	EnablePrefix      bool   `json:"enable-prefix"      mapstructure:"enable-prefix"      yaml:"enable-prefix"`
	Development       bool   `json:"development"        mapstructure:"development"        yaml:"development"`
	Level             string `json:"level"              mapstructure:"level"              yaml:"level"`
	Format            string `json:"format"             mapstructure:"format"             yaml:"format"`
	DisableCaller     bool   `json:"disable-caller"     mapstructure:"disable-caller"     yaml:"disable-caller"`
	DisableStacktrace bool   `json:"disable-stacktrace" mapstructure:"disable-stacktrace" yaml:"disable-stacktrace"`
	EnableColor       bool   `json:"enable-color"       mapstructure:"enable-color"       yaml:"enable-color"`
	Director          string `json:"director"           mapstructure:"director"           yaml:"director"`
	MaxAge            int    `json:"max-age"            mapstructure:"max-age"            yaml:"max-age"`
	LogInConsole      bool   `json:"log-in-console"     mapstructure:"log-in-console"     yaml:"log-in-console"`
}

func NewOptions() *Options {
	return &Options{
		Name:         defaultName,
		EnablePrefix: true,
		Level:        defaultLevel,
		Format:       consoleFormat,
		Director:     defaultDirector,
		LogInConsole: true,
	}
}

func (o *Options) Validate() []error {
	if o == nil {
		return []error{errors.New("nil options")}
	}

	var errs []error

	level := strings.TrimSpace(strings.ToLower(o.Level))
	if level != "" {
		var zapLevel zapcore.Level
		if err := zapLevel.UnmarshalText([]byte(level)); err != nil {
			errs = append(errs, err)
		}
	}

	format := strings.TrimSpace(strings.ToLower(o.Format))
	if format != "" && format != consoleFormat && format != jsonFormat {
		errs = append(errs, fmt.Errorf("not a valid log format: %q", o.Format))
	}

	if o.MaxAge < 0 {
		errs = append(errs, fmt.Errorf("max-age must be >= 0, got %d", o.MaxAge))
	}

	return errs
}

func resolveOptions(opts *Options) (*Options, error) {
	if opts == nil {
		return NewOptions(), nil
	}

	resolved := *opts
	defaults := NewOptions()

	if strings.TrimSpace(resolved.Name) == "" {
		resolved.Name = defaults.Name
	}
	if strings.TrimSpace(resolved.Level) == "" {
		resolved.Level = defaults.Level
	}
	if strings.TrimSpace(resolved.Format) == "" {
		resolved.Format = defaults.Format
	}
	if strings.TrimSpace(resolved.Director) == "" {
		resolved.Director = defaults.Director
	}

	// 对“几乎零值”的 Options 应用默认开关，避免配置缺失时退化成全 false。
	if !resolved.EnablePrefix &&
		!resolved.Development &&
		!resolved.DisableCaller &&
		!resolved.DisableStacktrace &&
		!resolved.EnableColor &&
		!resolved.LogInConsole {
		resolved.EnablePrefix = defaults.EnablePrefix
		resolved.LogInConsole = defaults.LogInConsole
	}

	if errs := resolved.Validate(); len(errs) > 0 {
		msgs := make([]string, 0, len(errs))
		for _, err := range errs {
			msgs = append(msgs, err.Error())
		}
		return nil, fmt.Errorf("invalid unilog options: %s", strings.Join(msgs, "; "))
	}

	return &resolved, nil
}
