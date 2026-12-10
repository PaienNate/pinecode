package email

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"html"
	"log"
	"mime"
	"net"
	"net/mail"
	"net/smtp"
	"strconv"
	"strings"
	"time"

	"auth/utils"
)

const (
	defaultSMTPTimeout = 15 * time.Second

	smtpTLSModeAuto     = "auto"
	smtpTLSModeStartTLS = "starttls"
	smtpTLSModeTLS      = "tls"
	smtpTLSModeNone     = "none"
)

type smtpChannel struct {
	name     string
	host     string
	port     int
	tlsMode  string
	timeout  time.Duration
	username string
	password string
	from     string
	fromName string
}

// SMTPClient SMTP邮件发送客户端（支持主渠道 + 多级备用渠道顺延发送）
type SMTPClient struct {
	host     string
	port     int
	tlsMode  string
	timeout  time.Duration
	username string
	password string
	from     string
	fromName string

	channels []smtpChannel

	// 测试用覆盖钩子（生产环境为 nil）
	tlsConfig   *tls.Config
	dialContext func(ctx context.Context, network, addr string) (net.Conn, error)
}

var smtpClient *SMTPClient

// InitSMTPClient 初始化SMTP客户端
func InitSMTPClient(config *utils.EmailConfig) {
	if config == nil || !config.Enabled {
		smtpClient = nil
		return
	}

	timeout := defaultSMTPTimeout
	if config.SMTPTimeout > 0 {
		timeout = time.Duration(config.SMTPTimeout) * time.Second
	}

	primary := smtpChannel{
		name:     "primary",
		host:     strings.TrimSpace(config.SMTPHost),
		port:     config.SMTPPort,
		tlsMode:  strings.TrimSpace(config.SMTPTLSMode),
		timeout:  timeout,
		username: strings.TrimSpace(config.SMTPUsername),
		password: config.SMTPPassword,
		from:     strings.TrimSpace(config.FromAddress),
		fromName: strings.TrimSpace(config.FromName),
	}

	channels := buildSMTPChannels(primary, config.SMTPBackups)

	smtpClient = &SMTPClient{
		host:     primary.host,
		port:     primary.port,
		tlsMode:  primary.tlsMode,
		timeout:  primary.timeout,
		username: primary.username,
		password: primary.password,
		from:     primary.from,
		fromName: primary.fromName,
		channels: channels,
	}
}

func buildSMTPChannels(primary smtpChannel, backups []utils.SMTPChannelConfig) []smtpChannel {
	channels := make([]smtpChannel, 0, 1+len(backups))
	if primary.host != "" || len(backups) == 0 {
		channels = append(channels, primary)
	}

	for i, b := range backups {
		host := strings.TrimSpace(b.SMTPHost)
		port := b.SMTPPort
		if host == "" && port <= 0 {
			continue
		}
		if host == "" {
			host = primary.host
		}
		if host == "" {
			continue
		}
		if port <= 0 {
			port = 587
		}

		name := strings.TrimSpace(b.Name)
		if name == "" {
			name = fmt.Sprintf("backup-%d", i+1)
		}

		chTimeout := primary.timeout
		if b.SMTPTimeout > 0 {
			chTimeout = time.Duration(b.SMTPTimeout) * time.Second
		}
		if chTimeout <= 0 {
			chTimeout = defaultSMTPTimeout
		}

		username := strings.TrimSpace(b.SMTPUsername)
		password := b.SMTPPassword
		// 仅在备用渠道与主渠道为同一 SMTP 主机（如仅切换端口）且未单独填凭据时继承主渠道账号密码，避免凭据误发给其他服务商
		if username == "" && password == "" && primary.host != "" && strings.EqualFold(host, primary.host) {
			username = primary.username
			password = primary.password
		}

		from := strings.TrimSpace(b.FromAddress)
		if from == "" {
			from = primary.from
		}
		fromName := strings.TrimSpace(b.FromName)
		if fromName == "" {
			fromName = primary.fromName
		}

		// 备用渠道未显式指定 smtpTlsMode 时使用 auto（不盲目继承主渠道模式，避免主 80/starttls 切到备 465/tls 时冲突）
		tlsMode := strings.TrimSpace(b.SMTPTLSMode)
		if tlsMode == "" {
			tlsMode = smtpTLSModeAuto
		}

		channels = append(channels, smtpChannel{
			name:     name,
			host:     host,
			port:     port,
			tlsMode:  tlsMode,
			timeout:  chTimeout,
			username: username,
			password: password,
			from:     from,
			fromName: fromName,
		})
	}

	return channels
}

// GetSMTPClient 获取SMTP客户端
func GetSMTPClient() *SMTPClient {
	return smtpClient
}

// IsEnabled 检查邮件服务是否可用
func IsEnabled() bool {
	return smtpClient != nil
}

func (c *SMTPClient) resolveChannels() []smtpChannel {
	if len(c.channels) > 0 {
		return c.channels
	}
	timeout := c.timeout
	if timeout <= 0 {
		timeout = defaultSMTPTimeout
	}
	return []smtpChannel{{
		name:     "primary",
		host:     strings.TrimSpace(c.host),
		port:     c.port,
		tlsMode:  strings.TrimSpace(c.tlsMode),
		timeout:  timeout,
		username: strings.TrimSpace(c.username),
		password: c.password,
		from:     strings.TrimSpace(c.from),
		fromName: strings.TrimSpace(c.fromName),
	}}
}

// Send 发送邮件
func (c *SMTPClient) Send(to, subject, body string) error {
	return c.SendContext(context.Background(), to, subject, body)
}

// SendContext 使用上下文与超时发送邮件；配置了备用渠道时按顺序逐级顺延尝试
func (c *SMTPClient) SendContext(ctx context.Context, to, subject, body string) error {
	if c == nil {
		return errors.New("SMTP client not initialized")
	}

	toAddr := sanitizeHeaderValue(to)
	if toAddr == "" {
		return errors.New("recipient email address is empty")
	}

	if ctx == nil {
		ctx = context.Background()
	}

	channels := c.resolveChannels()
	if len(channels) == 0 {
		return errors.New("no SMTP channel configured")
	}

	var failures []string
	var lastErr error
	for i, ch := range channels {
		if err := ctx.Err(); err != nil {
			if len(failures) == 0 {
				return err
			}
			failures = append(failures, fmt.Sprintf("[%s]: %v", ch.name, err))
			return fmt.Errorf("所有 SMTP 渠道均发送失败: %s", strings.Join(failures, "; "))
		}

		err := c.sendViaChannel(ctx, ch, toAddr, subject, body)
		if err == nil {
			if i > 0 {
				log.Printf("SMTP 邮件已通过备用渠道 [%s] (%s:%d) 发送成功", ch.name, ch.host, ch.port)
			}
			return nil
		}

		lastErr = err
		failures = append(failures, fmt.Sprintf("[%s %s:%d]: %v", ch.name, ch.host, ch.port, err))
		if i < len(channels)-1 {
			log.Printf("SMTP 渠道 [%s] (%s:%d) 发送失败: %v，尝试下一备用渠道", ch.name, ch.host, ch.port, err)
		}
	}

	if len(channels) == 1 {
		return lastErr
	}
	return fmt.Errorf("所有 SMTP 渠道均发送失败: %s", strings.Join(failures, "; "))
}

func (c *SMTPClient) sendViaChannel(ctx context.Context, ch smtpChannel, toAddr, subject, body string) error {
	host := strings.TrimSpace(ch.host)
	if host == "" {
		return errors.New("SMTP host is empty")
	}
	if ch.port <= 0 || ch.port > 65535 {
		return fmt.Errorf("invalid SMTP port: %d", ch.port)
	}

	fromAddr := sanitizeHeaderValue(ch.from)
	if fromAddr == "" {
		return errors.New("SMTP from address is empty")
	}

	mode, err := normalizeSMTPTLSMode(ch.tlsMode)
	if err != nil {
		return err
	}

	timeout := ch.timeout
	if timeout <= 0 {
		timeout = defaultSMTPTimeout
	}
	sendCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	msg := buildMessage(fromAddr, sanitizeHeaderValue(ch.fromName), toAddr, sanitizeHeaderValue(subject), body)
	addr := net.JoinHostPort(host, strconv.Itoa(ch.port))
	tlsCfg := c.buildTLSConfig(host)

	useImplicitTLS := mode == smtpTLSModeTLS || (mode == smtpTLSModeAuto && ch.port == 465)
	if useImplicitTLS {
		return c.sendWithImplicitTLS(sendCtx, ch, host, addr, tlsCfg, fromAddr, []string{toAddr}, msg)
	}

	requireStartTLS := mode == smtpTLSModeStartTLS || (mode == smtpTLSModeAuto && !isLocalhost(host))
	allowStartTLS := mode != smtpTLSModeNone
	return c.sendWithPlainOrStartTLS(sendCtx, ch, host, addr, tlsCfg, allowStartTLS, requireStartTLS, fromAddr, []string{toAddr}, msg)
}

func (c *SMTPClient) buildTLSConfig(host string) *tls.Config {
	if c.tlsConfig != nil {
		cfg := c.tlsConfig.Clone()
		if cfg.ServerName == "" {
			cfg.ServerName = host
		}
		if cfg.MinVersion == 0 {
			cfg.MinVersion = tls.VersionTLS12
		}
		return cfg
	}
	return &tls.Config{
		ServerName: host,
		MinVersion: tls.VersionTLS12,
	}
}

func (c *SMTPClient) dialTCP(ctx context.Context, timeout time.Duration, addr string) (net.Conn, error) {
	if c.dialContext != nil {
		return c.dialContext(ctx, "tcp", addr)
	}
	if timeout <= 0 {
		timeout = defaultSMTPTimeout
	}
	dialer := &net.Dialer{Timeout: timeout}
	return dialer.DialContext(ctx, "tcp", addr)
}

func (c *SMTPClient) sendWithImplicitTLS(ctx context.Context, ch smtpChannel, host, addr string, tlsCfg *tls.Config, from string, to []string, msg []byte) error {
	rawConn, err := c.dialTCP(ctx, ch.timeout, addr)
	if err != nil {
		return err
	}
	stopWatch := watchConnContext(ctx, rawConn)
	defer stopWatch()

	tlsConn := tls.Client(rawConn, tlsCfg)
	if err := tlsConn.HandshakeContext(ctx); err != nil {
		_ = rawConn.Close()
		return fmt.Errorf("TLS handshake failed: %w", err)
	}
	defer tlsConn.Close()

	client, err := smtp.NewClient(tlsConn, host)
	if err != nil {
		return err
	}
	defer client.Close()

	return deliverSMTP(client, ch, host, from, to, msg)
}

func (c *SMTPClient) sendWithPlainOrStartTLS(
	ctx context.Context,
	ch smtpChannel,
	host, addr string,
	tlsCfg *tls.Config,
	allowStartTLS, requireStartTLS bool,
	from string,
	to []string,
	msg []byte,
) error {
	conn, err := c.dialTCP(ctx, ch.timeout, addr)
	if err != nil {
		return err
	}
	defer conn.Close()

	stopWatch := watchConnContext(ctx, conn)
	defer stopWatch()

	client, err := smtp.NewClient(conn, host)
	if err != nil {
		return err
	}
	defer client.Close()

	if allowStartTLS {
		hasStartTLS, _ := client.Extension("STARTTLS")
		if hasStartTLS {
			if err := client.StartTLS(tlsCfg); err != nil {
				return fmt.Errorf("STARTTLS failed: %w", err)
			}
		} else if requireStartTLS {
			return fmt.Errorf("SMTP server %s does not support STARTTLS", addr)
		}
	}

	return deliverSMTP(client, ch, host, from, to, msg)
}

func deliverSMTP(client *smtp.Client, ch smtpChannel, host, from string, to []string, msg []byte) error {
	if ch.username != "" || ch.password != "" {
		auth := selectSMTPAuth(client, ch.username, ch.password, host)
		if err := client.Auth(auth); err != nil {
			return err
		}
	}
	if err := client.Mail(from); err != nil {
		return err
	}
	for _, rcpt := range to {
		if err := client.Rcpt(rcpt); err != nil {
			return err
		}
	}

	w, err := client.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(msg); err != nil {
		_ = w.Close()
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return client.Quit()
}

func watchConnContext(ctx context.Context, conn net.Conn) func() {
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	if ctx.Done() == nil {
		return func() {}
	}
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.SetDeadline(time.Now())
		case <-done:
		}
	}()
	return func() {
		close(done)
	}
}

func normalizeSMTPTLSMode(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", smtpTLSModeAuto:
		return smtpTLSModeAuto, nil
	case smtpTLSModeStartTLS, "start_tls":
		return smtpTLSModeStartTLS, nil
	case smtpTLSModeTLS, "ssl", "implicit", "smtps":
		return smtpTLSModeTLS, nil
	case smtpTLSModeNone, "plain", "off":
		return smtpTLSModeNone, nil
	default:
		return "", fmt.Errorf("unsupported smtpTlsMode %q (expected auto, starttls, tls, or none)", raw)
	}
}

func isLocalhost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

func selectSMTPAuth(client *smtp.Client, username, password, host string) smtp.Auth {
	if ok, mechanisms := client.Extension("AUTH"); ok {
		hasPlain := false
		hasLogin := false
		for _, mech := range strings.Fields(strings.ToUpper(mechanisms)) {
			switch mech {
			case "PLAIN":
				hasPlain = true
			case "LOGIN":
				hasLogin = true
			}
		}
		if !hasPlain && hasLogin {
			return &loginAuth{username: username, password: password, host: host}
		}
	}
	return smtp.PlainAuth("", username, password, host)
}

type loginAuth struct {
	username string
	password string
	host     string
}

func (a *loginAuth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	if !server.TLS && !isLocalhost(server.Name) {
		return "", nil, errors.New("unencrypted connection")
	}
	if server.Name != a.host {
		return "", nil, errors.New("wrong host name")
	}
	return "LOGIN", nil, nil
}

func (a *loginAuth) Next(fromServer []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}
	prompt := strings.ToLower(strings.TrimSpace(string(fromServer)))
	switch {
	case strings.Contains(prompt, "user"):
		return []byte(a.username), nil
	case strings.Contains(prompt, "pass"):
		return []byte(a.password), nil
	default:
		return nil, fmt.Errorf("unexpected SMTP LOGIN challenge: %q", string(fromServer))
	}
}

func sanitizeHeaderValue(value string) string {
	value = strings.ReplaceAll(value, "\r", "")
	value = strings.ReplaceAll(value, "\n", "")
	return strings.TrimSpace(value)
}

func buildMessage(fromAddr, fromName, toAddr, subject, body string) []byte {
	fromHeader := fromAddr
	if fromName != "" {
		fromHeader = (&mail.Address{Name: fromName, Address: fromAddr}).String()
	}

	var message strings.Builder
	message.WriteString("From: " + fromHeader + "\r\n")
	message.WriteString("To: " + toAddr + "\r\n")
	message.WriteString("Subject: " + mime.BEncoding.Encode("utf-8", subject) + "\r\n")
	message.WriteString("Date: " + time.Now().Format(time.RFC1123Z) + "\r\n")
	message.WriteString("MIME-Version: 1.0\r\n")
	message.WriteString("Content-Type: text/html; charset=UTF-8\r\n")
	message.WriteString("\r\n")
	message.WriteString(body)
	return []byte(message.String())
}

// SendVerifyCode 发送验证码邮件
func (c *SMTPClient) SendVerifyCode(to, code string, expireMinutes int) error {
	return c.SendVerifyCodeContext(context.Background(), to, code, expireMinutes)
}

// SendVerifyCodeContext 使用上下文发送验证码邮件
func (c *SMTPClient) SendVerifyCodeContext(ctx context.Context, to, code string, expireMinutes int) error {
	subject := "验证码"
	body := fmt.Sprintf(`
<!DOCTYPE html>
<html>
<head>
    <meta charset="UTF-8">
</head>
<body style="font-family: Arial, sans-serif; line-height: 1.6; color: #333;">
    <div style="max-width: 600px; margin: 0 auto; padding: 20px;">
        <h2 style="color: #2c3e50;">邮箱验证码</h2>
        <p>您的验证码是：</p>
        <div style="background-color: #f8f9fa; padding: 15px; border-radius: 5px; text-align: center; margin: 20px 0;">
            <span style="font-size: 32px; font-weight: bold; color: #3498db; letter-spacing: 5px;">%s</span>
        </div>
        <p>验证码有效期为 <strong>%d 分钟</strong>，请尽快使用。</p>
        <p style="color: #999; font-size: 12px;">如果这不是您的操作，请忽略此邮件。</p>
    </div>
</body>
</html>
`, code, expireMinutes)

	return c.SendContext(ctx, to, subject, body)
}

// SendPasswordReset 发送密码重置邮件
func (c *SMTPClient) SendPasswordReset(to, resetURL string, expireMinutes int) error {
	return c.SendPasswordResetContext(context.Background(), to, resetURL, expireMinutes)
}

// SendPasswordResetContext 使用上下文发送密码重置邮件
func (c *SMTPClient) SendPasswordResetContext(ctx context.Context, to, resetURL string, expireMinutes int) error {
	subject := "密码重置"
	body := fmt.Sprintf(`
<!DOCTYPE html>
<html>
<head>
    <meta charset="UTF-8">
</head>
<body style="font-family: Arial, sans-serif; line-height: 1.6; color: #333;">
    <div style="max-width: 600px; margin: 0 auto; padding: 20px;">
        <h2 style="color: #2c3e50;">重置密码</h2>
        <p>我们收到您的密码重置请求，请点击下方按钮设置新密码：</p>
        <div style="margin: 24px 0; text-align: center;">
            <a href="%s" style="display: inline-block; background: #3498db; color: #fff; padding: 12px 24px; text-decoration: none; border-radius: 6px;">重置密码</a>
        </div>
        <p>该链接有效期为 <strong>%d 分钟</strong>，请尽快完成操作。</p>
        <p style="color: #999; font-size: 12px;">如果这不是您的操作，请忽略此邮件。</p>
    </div>
</body>
</html>
`, html.EscapeString(resetURL), expireMinutes)

	return c.SendContext(ctx, to, subject, body)
}
