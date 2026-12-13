package api

import (
	"context"
	"log/slog"
	"time"

	"github.com/thejerf/suture/v4"
)

func newRootSupervisor() *suture.Supervisor {
	return suture.New("pinecode", suture.Spec{
		EventHook: logSupervisorEvent,
	})
}

func logSupervisorEvent(e suture.Event) {
	switch ev := e.(type) {
	case suture.EventServicePanic:
		slog.Default().Error("supervised service panicked",
			"supervisor", ev.SupervisorName,
			"service", ev.ServiceName,
			"panic", ev.PanicMsg,
			"stack", ev.Stacktrace,
		)
	case suture.EventServiceTerminate:
		if ev.Err != nil {
			slog.Default().Warn("supervised service terminated",
				"supervisor", ev.SupervisorName,
				"service", ev.ServiceName,
				"error", ev.Err,
				"restarting", ev.Restarting,
			)
		}
	case suture.EventBackoff:
		slog.Default().Warn("supervisor entering backoff",
			"supervisor", ev.SupervisorName,
		)
	case suture.EventResume:
		slog.Default().Info("supervisor resumed from backoff",
			"supervisor", ev.SupervisorName,
		)
	case suture.EventStopTimeout:
		slog.Default().Warn("supervised service stop timed out",
			"supervisor", ev.SupervisorName,
			"service", ev.ServiceName,
		)
	}
}

type namedFuncService struct {
	name string
	fn   func(context.Context) error
}

func (s namedFuncService) String() string { return s.name }

func (s namedFuncService) Serve(ctx context.Context) error {
	return s.fn(ctx)
}

func funcService(name string, fn func(context.Context) error) suture.Service {
	return namedFuncService{name: name, fn: fn}
}

func oneShotService(name string, fn func(context.Context) error) suture.Service {
	return namedFuncService{
		name: name,
		fn: func(ctx context.Context) error {
			if err := fn(ctx); err != nil {
				return err
			}
			return suture.ErrDoNotRestart
		},
	}
}

func periodicService(name string, interval time.Duration, fn func(context.Context) error) suture.Service {
	return namedFuncService{
		name: name,
		fn: func(ctx context.Context) error {
			ticker := time.NewTicker(interval)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-ticker.C:
					if err := fn(ctx); err != nil {
						return err
					}
				}
			}
		},
	}
}
