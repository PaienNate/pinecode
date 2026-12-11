package api

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/http/pprof"
	"net/netip"
	"os"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"auth/api/h"
)

// mountPprof registers Go's net/http/pprof endpoints under /debug/pprof on the
// main Gin router behind admin authentication (or loopback-only in --no-auth
// mode). Explicit registration avoids importing net/http/pprof for side effects
// on http.DefaultServeMux.
func mountPprof(router *gin.Engine, adminTokens []string, noAuth bool) {
	group := router.Group("/debug/pprof", h.ProtectPprof(adminTokens, noAuth))
	group.GET("/", gin.WrapF(pprof.Index))
	group.GET("/cmdline", gin.WrapF(pprof.Cmdline))
	group.GET("/profile", gin.WrapF(pprof.Profile))
	group.POST("/symbol", gin.WrapF(pprof.Symbol))
	group.GET("/symbol", gin.WrapF(pprof.Symbol))
	group.GET("/trace", gin.WrapF(pprof.Trace))
	for _, name := range []string{"allocs", "block", "goroutine", "heap", "mutex", "threadcreate"} {
		group.GET("/"+name, gin.WrapH(pprof.Handler(name)))
	}
}

// resolvePprofAddr picks the dedicated loopback pprof listener address, if any:
// PINECODE_PPROF_ADDR overrides config.PprofAddr (and CLI --pprof writes into
// config.PprofAddr before api.Init).
func resolvePprofAddr(configured string) string {
	if env := strings.TrimSpace(os.Getenv("PINECODE_PPROF_ADDR")); env != "" {
		return env
	}
	return strings.TrimSpace(configured)
}

// startPprofListener launches an optional loopback-only pprof HTTP server so
// `go tool pprof http://127.0.0.1:6060/debug/pprof/...` works locally without
// auth headers. Non-loopback bind addresses are refused to prevent accidental
// public exposure of profiling endpoints.
func startPprofListener(ctx context.Context, addr string) error {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return nil
	}
	if !isLoopbackListenAddr(addr) {
		return fmt.Errorf("pprof listener must bind to a loopback address (e.g. 127.0.0.1:6060), got %q", addr)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/debug/pprof/", pprof.Index)
	mux.HandleFunc("/debug/pprof/cmdline", pprof.Cmdline)
	mux.HandleFunc("/debug/pprof/profile", pprof.Profile)
	mux.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
	mux.HandleFunc("/debug/pprof/trace", pprof.Trace)

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen pprof %s: %w", addr, err)
	}
	srv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	log.Printf("pprof loopback server listening on http://%s/debug/pprof/", ln.Addr().String())
	go func() {
		<-ctx.Done()
		stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(stopCtx)
	}()
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("pprof server stopped: %v", err)
		}
	}()
	return nil
}

func isLoopbackListenAddr(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	host = strings.Trim(strings.TrimSpace(host), "[]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip, err := netip.ParseAddr(host)
	return err == nil && ip.Unmap().IsLoopback()
}
