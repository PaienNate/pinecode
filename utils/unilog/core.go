package unilog

import (
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

func NewCore(opts *Options) (zapcore.Core, error) {
	cfg, err := resolveOptions(opts)
	if err != nil {
		return nil, err
	}

	minLevel := normalizeLevel(cfg.Level)
	levels := []zapcore.Level{
		zapcore.DebugLevel,
		zapcore.InfoLevel,
		zapcore.WarnLevel,
		zapcore.ErrorLevel,
		zapcore.DPanicLevel,
		zapcore.PanicLevel,
		zapcore.FatalLevel,
	}

	cores := make([]zapcore.Core, 0, len(levels))
	for _, lvl := range levels {
		if lvl < minLevel {
			continue
		}

		writer, err := newWriteSyncer(cfg, lvl.String())
		if err != nil {
			return nil, err
		}

		level := lvl
		core := zapcore.NewCore(
			newEncoder(cfg),
			writer,
			zap.LevelEnablerFunc(func(entLevel zapcore.Level) bool {
				return entLevel == level
			}),
		)
		cores = append(cores, core)
	}

	if len(cores) == 0 {
		return zapcore.NewNopCore(), nil
	}
	if len(cores) == 1 {
		return cores[0], nil
	}
	return zapcore.NewTee(cores...), nil
}

func New(opts *Options) (*zap.Logger, error) {
	cfg, err := resolveOptions(opts)
	if err != nil {
		return nil, err
	}

	core, err := NewCore(cfg)
	if err != nil {
		return nil, err
	}

	zapOptions := make([]zap.Option, 0, 3)
	if !cfg.DisableCaller {
		zapOptions = append(zapOptions, zap.AddCaller())
	}
	if !cfg.DisableStacktrace {
		zapOptions = append(zapOptions, zap.AddStacktrace(zapcore.PanicLevel))
	}
	if cfg.Development {
		zapOptions = append(zapOptions, zap.Development())
	}

	return zap.New(core, zapOptions...), nil
}
