package api

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"auth/internal/platform"
	"auth/internal/servetray"
	"auth/model"
	"auth/service/session"
)

// noAuthListenAddress keeps the historical default of tying an unauthenticated
// server to loopback, and leaves any address the user named untouched: this is
// a single-user agent, and the deployment may serve the LAN without a login.
func noAuthListenAddress(addr string) string {
	if addr == ":4007" {
		return "127.0.0.1:4007"
	}
	return addr
}

func serveHTTP(ctx context.Context, addr string, handler http.Handler) error {
	if addr == "" {
		addr = ":http"
	}
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	defer listener.Close()
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second}
	serve := func(ctx context.Context) error {
		done := make(chan struct{})
		shutdown := context.AfterFunc(ctx, func() {
			defer close(done)
			stop, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := srv.Shutdown(stop); err != nil {
				slog.WarnContext(ctx, "HTTP shutdown timed out", "error", err) //nolint:sloglint // the process logger is slog's default
				_ = srv.Close()
			}
		})
		err := srv.Serve(listener)
		if !shutdown() {
			<-done
		}
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
	if !servetray.Available() {
		return serve(ctx)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	webURL := servetray.BrowserURL(listener.Addr())
	opts := servetray.Options{URL: webURL, OpenURL: platform.OpenBrowser, Quit: cancel, Log: slog.Default(), NewSession: func(folder string) (string, error) {
		row, err := session.Create(model.GetDB(), session.CreateInput{Directory: folder})
		if err != nil {
			return "", err
		}
		return row.ID, nil
	}}
	if rows, err := session.List(model.GetDB(), session.Filter{Limit: 100}); err != nil {
		slog.WarnContext(ctx, "could not load recent tray projects", "error", err) //nolint:sloglint // the process logger is slog's default
	} else {
		for _, row := range rows {
			if stat, err := os.Stat(row.Directory); err == nil && stat.IsDir() {
				opts.RecentFolders = append(opts.RecentFolders, row.Directory)
			}
		}
	}
	if dir, err := filepath.Abs("data/tray"); err == nil {
		if stop, err := servetray.StartControl(ctx, dir, webURL, opts.NewSession); err == nil {
			opts.Home = dir
			defer stop()
		} else {
			slog.WarnContext(ctx, "Explorer integration unavailable", "error", err) //nolint:sloglint // the process logger is slog's default
		}
	}
	return servetray.Run(ctx, opts, serve)
}
