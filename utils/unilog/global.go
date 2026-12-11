package unilog

import (
	"log/slog"

	"go.uber.org/zap"
	"go.uber.org/zap/exp/zapslog"
)

// Setup constructs a unilog zap.Logger and wires it into zap globals, the Go
// standard library log package, and log/slog's default logger. Call the
// returned cleanup function on shutdown to flush buffers and restore globals.
func Setup(opts *Options) (*zap.Logger, func(), error) {
	cfg, err := resolveOptions(opts)
	if err != nil {
		return nil, nil, err
	}

	logger, err := New(cfg)
	if err != nil {
		return nil, nil, err
	}

	undoGlobals := zap.ReplaceGlobals(logger)
	undoStdLog := zap.RedirectStdLog(logger)
	prevSlog := slog.Default()
	slog.SetDefault(slog.New(zapslog.NewHandler(
		logger.Core(),
		zapslog.WithCaller(!cfg.DisableCaller),
	)))

	cleanup := func() {
		slog.SetDefault(prevSlog)
		undoStdLog()
		undoGlobals()
		_ = logger.Sync()
	}
	return logger, cleanup, nil
}
