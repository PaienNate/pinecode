package egress

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/PaienNate/pineagent/redact"
)

const (
	dialTimeout       = 15 * time.Second
	proxyReadHeaderTO = 15 * time.Second
)

// ApproveFunc decides whether an unlisted destination host:port should be
// allowed when policy evaluates to DecisionAsk.
type ApproveFunc func(ctx context.Context, host, port string) (Decision, error)

// Service runs the loopback HTTP/CONNECT and SOCKS5 egress policy proxies.
// It is safe to run under suture.Supervisor and supports hot config updates.
type Service struct {
	mu           sync.RWMutex
	cfg          Config
	placeholders map[string]string // envName -> stable per-process placeholder
	activeCreds  []activeCredential
	httpAddr     string
	socksAddr    string
	approve      ApproveFunc
	sessionAllow map[string]bool // "host" allowed for this server lifetime via Ask
	transport    *http.Transport
}

// NewService creates a new egress proxy Service with initial cfg.
func NewService(cfg Config, approve ApproveFunc) *Service {
	s := &Service{
		placeholders: make(map[string]string),
		sessionAllow: make(map[string]bool),
		approve:      approve,
		transport: &http.Transport{
			Proxy: nil, // Never recurse back into HTTP_PROXY.
			DialContext: (&net.Dialer{
				Timeout:   dialTimeout,
				KeepAlive: 30 * time.Second,
			}).DialContext,
			MaxIdleConns:          64,
			IdleConnTimeout:       60 * time.Second,
			TLSHandshakeTimeout:   10 * time.Second,
			ExpectContinueTimeout: 2 * time.Second,
		},
	}
	s.UpdateConfig(cfg)
	return s
}

// UpdateConfig atomically swaps rules and credentials, preserving existing
// per-env placeholder tokens and refreshing the shared secret redactor.
func (s *Service) UpdateConfig(cfg Config) {
	if s == nil {
		return
	}
	s.mu.Lock()
	cfg.DefaultPolicy = normalizeDecision(cfg.DefaultPolicy, DecisionAllow)
	s.cfg = cfg
	creds := make([]activeCredential, 0, len(cfg.Credentials))
	for _, rule := range cfg.Credentials {
		envName := strings.TrimSpace(rule.EnvName)
		if envName == "" || strings.TrimSpace(rule.Secret) == "" {
			continue
		}
		ph, ok := s.placeholders[envName]
		if !ok {
			ph = newBrokerPlaceholder(envName)
			s.placeholders[envName] = ph
		}
		rule.EnvName = envName
		creds = append(creds, activeCredential{
			rule:        rule,
			placeholder: ph,
		})
	}
	s.activeCreds = creds
	s.mu.Unlock()

	redact.Default().SetSource("egress", brokerRedactionEntries(creds))
}

// Config returns a copy of the active egress configuration.
func (s *Service) Config() Config {
	if s == nil {
		return DefaultConfig()
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	cp := s.cfg
	cp.DomainRules = append([]DomainRule(nil), s.cfg.DomainRules...)
	cp.Credentials = append([]CredentialRule(nil), s.cfg.Credentials...)
	return cp
}

// HTTPProxyURL returns the active loopback HTTP proxy URL, or "" if not started.
func (s *Service) HTTPProxyURL() string {
	if s == nil {
		return ""
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.httpAddr == "" {
		return ""
	}
	return "http://" + s.httpAddr
}

// SOCKSProxyURL returns the active loopback SOCKS5 proxy URL, or "" if not started.
func (s *Service) SOCKSProxyURL() string {
	if s == nil {
		return ""
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.socksAddr == "" {
		return ""
	}
	return "socks5://" + s.socksAddr
}

// ShellEnv returns proxy variables and harmless broker placeholder variables to
// inject into child shell/job environments. When egress is disabled or not
// listening, it returns nil.
func (s *Service) ShellEnv() []string {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	enabled := s.cfg.Enabled
	httpAddr := s.httpAddr
	socksAddr := s.socksAddr
	creds := append([]activeCredential(nil), s.activeCreds...)
	s.mu.RUnlock()

	if !enabled || httpAddr == "" {
		return nil
	}
	env := make([]string, 0, 6+len(creds))
	httpURL := "http://" + httpAddr
	env = append(env,
		"HTTP_PROXY="+httpURL,
		"HTTPS_PROXY="+httpURL,
		"http_proxy="+httpURL,
		"https_proxy="+httpURL,
		"NO_PROXY=127.0.0.1,localhost,::1",
		"no_proxy=127.0.0.1,localhost,::1",
	)
	if socksAddr != "" {
		env = append(env, "ALL_PROXY=socks5://"+socksAddr)
	}
	for _, c := range creds {
		env = append(env, c.rule.EnvName+"="+c.placeholder)
	}
	return env
}

// Serve binds loopback HTTP/CONNECT and SOCKS5 listeners and serves until ctx
// is cancelled (compatible with suture.Supervisor).
func (s *Service) Serve(ctx context.Context) error {
	httpLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("egress http listen: %w", err)
	}
	socksLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		_ = httpLn.Close()
		return fmt.Errorf("egress socks5 listen: %w", err)
	}

	s.mu.Lock()
	s.httpAddr = httpLn.Addr().String()
	s.socksAddr = socksLn.Addr().String()
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		s.httpAddr = ""
		s.socksAddr = ""
		s.mu.Unlock()
		_ = httpLn.Close()
		_ = socksLn.Close()
	}()

	srv := &http.Server{
		Handler:           http.HandlerFunc(s.handleHTTP),
		ReadHeaderTimeout: proxyReadHeaderTO,
	}

	errCh := make(chan error, 2)
	go func() {
		if serveErr := srv.Serve(httpLn); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			errCh <- serveErr
		}
	}()
	go func() {
		if serveErr := s.serveSOCKS5(ctx, socksLn); serveErr != nil && ctx.Err() == nil {
			errCh <- serveErr
		}
	}()

	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
		_ = socksLn.Close()
		return ctx.Err()
	case err := <-errCh:
		_ = srv.Close()
		_ = socksLn.Close()
		return err
	}
}

func (s *Service) authorizeDestination(ctx context.Context, host, port string) error {
	normHost := strings.ToLower(strings.TrimSpace(strings.TrimSuffix(host, ".")))
	if normHost == "" {
		return errors.New("empty destination host")
	}

	s.mu.RLock()
	cfg := s.cfg
	httpAddr := s.httpAddr
	socksAddr := s.socksAddr
	sessionApproved := s.sessionAllow[normHost]
	approveFn := s.approve
	s.mu.RUnlock()

	target := net.JoinHostPort(normHost, port)
	if target == httpAddr || target == socksAddr {
		return errors.New("loopback proxy self-recursion blocked")
	}
	if !cfg.Enabled {
		return nil
	}

	decision := EvaluateDomain(cfg, normHost)
	if decision == DecisionAllow || (decision == DecisionAsk && sessionApproved) {
		return nil
	}
	if decision == DecisionDeny {
		return fmt.Errorf("egress denied by domain policy for %s", normHost)
	}
	// DecisionAsk: consult interactive approval hook if provided.
	if approveFn == nil {
		return fmt.Errorf("egress requires approval for %s (no interactive approver available)", normHost)
	}
	verdict, err := approveFn(ctx, normHost, port)
	if err != nil {
		return fmt.Errorf("egress approval failed for %s: %w", normHost, err)
	}
	if verdict == DecisionAllow {
		s.mu.Lock()
		s.sessionAllow[normHost] = true
		s.mu.Unlock()
		return nil
	}
	return fmt.Errorf("egress rejected for %s", normHost)
}

func (s *Service) handleHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodConnect {
		s.handleConnect(w, r)
		return
	}

	if r.URL == nil || r.URL.Host == "" {
		http.Error(w, "absolute URL required for proxy request", http.StatusBadRequest)
		return
	}
	host := r.URL.Hostname()
	port := r.URL.Port()
	if port == "" {
		if strings.EqualFold(r.URL.Scheme, "https") {
			port = "443"
		} else {
			port = "80"
		}
	}
	if err := s.authorizeDestination(r.Context(), host, port); err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}

	outReq := r.Clone(r.Context())
	outReq.RequestURI = ""
	outReq.Header.Del("Proxy-Connection")
	outReq.Header.Del("Proxy-Authorization")

	s.mu.RLock()
	creds := append([]activeCredential(nil), s.activeCreds...)
	s.mu.RUnlock()

	if blocked, reason := substituteRequest(outReq, creds); blocked {
		slog.Default().WarnContext(r.Context(), "egress credential broker blocked unauthorized request", "reason", reason)
		http.Error(w, reason, http.StatusForbidden)
		return
	}

	resp, err := s.transport.RoundTrip(outReq)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer func() { _ = resp.Body.Close() }()

	for k, vals := range resp.Header {
		for _, v := range vals {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

func (s *Service) handleConnect(w http.ResponseWriter, r *http.Request) {
	host, port, err := net.SplitHostPort(r.Host)
	if err != nil {
		host = r.Host
		port = "443"
	}
	if authErr := s.authorizeDestination(r.Context(), host, port); authErr != nil {
		http.Error(w, authErr.Error(), http.StatusForbidden)
		return
	}

	upstream, err := (&net.Dialer{Timeout: dialTimeout}).DialContext(r.Context(), "tcp", net.JoinHostPort(host, port))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}

	hj, ok := w.(http.Hijacker)
	if !ok {
		_ = upstream.Close()
		http.Error(w, "hijacking unsupported", http.StatusInternalServerError)
		return
	}
	clientConn, _, err := hj.Hijack()
	if err != nil {
		_ = upstream.Close()
		return
	}

	_, _ = clientConn.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n"))
	tunnelBidirectional(clientConn, upstream)
}

func (s *Service) serveSOCKS5(ctx context.Context, ln net.Listener) error {
	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return nil //nolint:nilerr // graceful listener shutdown on context cancellation or close
			}
			return err
		}
		go s.handleSOCKS5Conn(ctx, conn)
	}
}

func (s *Service) handleSOCKS5Conn(ctx context.Context, conn net.Conn) {
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(15 * time.Second))

	// Greeting: VER(1) NMETHODS(1) METHODS(N)
	var hdr [2]byte
	if _, err := io.ReadFull(conn, hdr[:]); err != nil || hdr[0] != 0x05 {
		return
	}
	methods := make([]byte, hdr[1])
	if _, err := io.ReadFull(conn, methods); err != nil {
		return
	}
	// Accept NO AUTH (0x00).
	if _, err := conn.Write([]byte{0x05, 0x00}); err != nil {
		return
	}

	// Request: VER(1) CMD(1) RSV(1) ATYP(1)
	var req [4]byte
	if _, err := io.ReadFull(conn, req[:]); err != nil || req[0] != 0x05 || req[1] != 0x01 {
		_, _ = conn.Write([]byte{0x05, 0x07, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
		return
	}

	var host string
	switch req[3] {
	case 0x01: // IPv4
		var ip [4]byte
		if _, err := io.ReadFull(conn, ip[:]); err != nil {
			return
		}
		host = net.IP(ip[:]).String()
	case 0x03: // Domain
		var l [1]byte
		if _, err := io.ReadFull(conn, l[:]); err != nil {
			return
		}
		domain := make([]byte, l[0])
		if _, err := io.ReadFull(conn, domain); err != nil {
			return
		}
		host = string(domain)
	case 0x04: // IPv6
		var ip [16]byte
		if _, err := io.ReadFull(conn, ip[:]); err != nil {
			return
		}
		host = net.IP(ip[:]).String()
	default:
		_, _ = conn.Write([]byte{0x05, 0x08, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
		return
	}

	var portBuf [2]byte
	if _, err := io.ReadFull(conn, portBuf[:]); err != nil {
		return
	}
	port := strconv.Itoa(int(binary.BigEndian.Uint16(portBuf[:])))

	if err := s.authorizeDestination(ctx, host, port); err != nil {
		// 0x02 = connection not allowed by ruleset
		_, _ = conn.Write([]byte{0x05, 0x02, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
		return
	}

	upstream, err := (&net.Dialer{Timeout: dialTimeout}).DialContext(ctx, "tcp", net.JoinHostPort(host, port))
	if err != nil {
		_, _ = conn.Write([]byte{0x05, 0x05, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
		return
	}
	if _, err := conn.Write([]byte{0x05, 0x00, 0x00, 0x01, 0, 0, 0, 0, 0, 0}); err != nil {
		_ = upstream.Close()
		return
	}
	_ = conn.SetDeadline(time.Time{})
	tunnelBidirectional(conn, upstream)
}

func tunnelBidirectional(a, b net.Conn) {
	var wg sync.WaitGroup
	wg.Add(2)
	cp := func(dst, src net.Conn) {
		defer wg.Done()
		_, _ = io.Copy(dst, src)
		if tc, ok := dst.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
	}
	go cp(a, b)
	go cp(b, a)
	wg.Wait()
	_ = a.Close()
	_ = b.Close()
}
