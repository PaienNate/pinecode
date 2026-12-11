package unilog

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	rotatelogs "github.com/lestrrat-go/file-rotatelogs"
	"go.uber.org/zap/zapcore"
)

func newWriteSyncer(opts *Options, level string) (zapcore.WriteSyncer, error) {
	director := defaultDirector
	if opts != nil && opts.Director != "" {
		director = filepath.Clean(opts.Director)
	}

	todayDir := filepath.Join(director, time.Now().Format("2006-01-02"))
	if err := os.MkdirAll(todayDir, 0o755); err != nil {
		return nil, err
	}

	name := defaultName
	if opts != nil && opts.Name != "" {
		name = normalizeName(opts.Name)
	}
	logPath := filepath.Join(director, "%Y-%m-%d", fmt.Sprintf("%s-%s.log", name, level))

	options := []rotatelogs.Option{
		rotatelogs.WithClock(rotatelogs.Local),
		rotatelogs.WithRotationTime(24 * time.Hour),
	}
	if opts != nil && opts.MaxAge > 0 {
		options = append(options, rotatelogs.WithMaxAge(time.Duration(opts.MaxAge)*24*time.Hour))
	}

	logWriter, err := rotatelogs.New(logPath, options...)
	if err != nil {
		return nil, err
	}

	fileSyncer := zapcore.AddSync(logWriter)
	if opts != nil && opts.LogInConsole {
		return zapcore.NewMultiWriteSyncer(zapcore.AddSync(os.Stdout), fileSyncer), nil
	}
	return fileSyncer, nil
}
