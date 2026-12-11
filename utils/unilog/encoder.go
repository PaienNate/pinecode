package unilog

import (
	"strings"
	"time"

	"go.uber.org/zap/zapcore"
)

func newEncoderConfig(opts *Options) zapcore.EncoderConfig {
	format := normalizeFormat(opts)
	return zapcore.EncoderConfig{
		MessageKey:     "message",
		LevelKey:       "level",
		TimeKey:        "time",
		NameKey:        "logger",
		CallerKey:      "caller",
		StacktraceKey:  "stacktrace",
		LineEnding:     zapcore.DefaultLineEnding,
		EncodeLevel:    levelEncoder(opts),
		EncodeTime:     timeEncoder(format, prefixString(opts)),
		EncodeDuration: zapcore.SecondsDurationEncoder,
		EncodeCaller:   zapcore.ShortCallerEncoder,
		EncodeName:     zapcore.FullNameEncoder,
	}
}

func newEncoder(opts *Options) zapcore.Encoder {
	cfg := newEncoderConfig(opts)
	if normalizeFormat(opts) == jsonFormat {
		return zapcore.NewJSONEncoder(cfg)
	}
	return zapcore.NewConsoleEncoder(cfg)
}

func levelEncoder(opts *Options) zapcore.LevelEncoder {
	if normalizeFormat(opts) == consoleFormat && opts != nil && opts.EnableColor {
		return zapcore.LowercaseColorLevelEncoder
	}
	return zapcore.LowercaseLevelEncoder
}

func timeEncoder(format string, prefix string) zapcore.TimeEncoder {
	return func(t time.Time, enc zapcore.PrimitiveArrayEncoder) {
		if format == consoleFormat && prefix != "" {
			enc.AppendString(prefix)
		}
		enc.AppendString(t.Format(defaultTimeStamp))
	}
}

func prefixString(opts *Options) string {
	if opts == nil || !opts.EnablePrefix {
		return ""
	}
	name := normalizeName(opts.Name)
	if name == "" {
		return ""
	}
	return "[" + name + "]"
}

func normalizeFormat(opts *Options) string {
	if opts == nil {
		return consoleFormat
	}
	format := strings.TrimSpace(strings.ToLower(opts.Format))
	if format == "" {
		return consoleFormat
	}
	if format != consoleFormat && format != jsonFormat {
		return consoleFormat
	}
	return format
}

func normalizeName(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return defaultName
	}
	replacer := strings.NewReplacer("/", "-", "\\", "-", ":", "-", " ", "-", "\t", "-", "\n", "-", "\r", "-")
	name = replacer.Replace(name)
	name = strings.Trim(name, "-_.")
	if name == "" {
		return defaultName
	}
	return name
}

func normalizeLevel(level string) zapcore.Level {
	level = strings.TrimSpace(strings.ToLower(level))
	if level == "" {
		return zapcore.InfoLevel
	}
	var parsed zapcore.Level
	if err := parsed.UnmarshalText([]byte(level)); err != nil {
		return zapcore.InfoLevel
	}
	return parsed
}
