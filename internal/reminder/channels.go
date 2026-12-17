package reminder

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/smtp"
	"strings"
	"time"

	"yice/internal/store"
)

// Message is a channel-agnostic reminder payload.
type Message struct {
	OwnerID        string
	JobID          string
	ItemType       string
	Title          string
	Body           string
	ToEmail        string
	AttemptNo      int
	IncludeContent bool
}

func sanitizeHeader(s string) string {
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	return strings.TrimSpace(s)
}

// SMTPChannel sends reminders through the configured SMTP server.
type SMTPChannel struct {
	Store *store.Store
}

func (c *SMTPChannel) Configured(ctx context.Context) bool {
	return c.Store.SMTPConfigured(ctx)
}

func (c *SMTPChannel) Send(ctx context.Context, msg Message) (string, string, error) {
	cfg, err := c.Store.GetSMTP(ctx)
	if err != nil {
		return "", "smtp_error", err
	}
	if !cfg.Enabled || strings.TrimSpace(cfg.Host) == "" || strings.TrimSpace(cfg.FromAddress) == "" {
		return "", "smtp_not_configured", fmt.Errorf("smtp is not configured")
	}
	if strings.TrimSpace(msg.ToEmail) == "" {
		return "", "no_notify_email", fmt.Errorf("no notify email configured")
	}
	return sendSMTPMail(ctx, cfg, cfg.FromAddress, cfg.FromName, msg.ToEmail, msg.Title, msg.Body, msg.JobID, msg.AttemptNo)
}

// SendTest sends a test email.
func (c *SMTPChannel) SendTest(ctx context.Context, to string) (string, error) {
	cfg, err := c.Store.GetSMTP(ctx)
	if err != nil {
		return "", err
	}
	if !cfg.Enabled || strings.TrimSpace(cfg.Host) == "" || strings.TrimSpace(cfg.FromAddress) == "" {
		return "", fmt.Errorf("smtp is not configured")
	}
	if strings.TrimSpace(to) == "" {
		return "", fmt.Errorf("recipient is required")
	}
	_, _, err = sendSMTPMail(ctx, cfg, cfg.FromAddress, cfg.FromName, to, "一册 SMTP 测试", "这是一封来自一册的测试邮件。", "test", 1)
	if err != nil {
		return "", err
	}
	return cfg.FromAddress, nil
}

func sendSMTPMail(ctx context.Context, cfg *store.SMTPConfig, fromAddr, fromName, to, subject, body, jobID string, attempt int) (string, string, error) {
	addr := net.JoinHostPort(cfg.Host, fmt.Sprintf("%d", cfg.Port))
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	tlsCfg := &tls.Config{ServerName: cfg.Host, MinVersion: tls.VersionTLS12}
	var client *smtp.Client
	var conn net.Conn
	if cfg.TLSMode == "tls" {
		td := &tls.Dialer{NetDialer: dialer, Config: tlsCfg}
		c, err := td.DialContext(ctx, "tcp", addr)
		if err != nil {
			return "", "smtp_connect_error", fmt.Errorf("smtp tls dial: %w", err)
		}
		conn = c
	} else {
		c, err := dialer.DialContext(ctx, "tcp", addr)
		if err != nil {
			return "", "smtp_connect_error", fmt.Errorf("smtp dial: %w", err)
		}
		conn = c
	}
	defer conn.Close()
	// Bound blocking SMTP reads/writes and abort promptly on context cancellation
	// so a stalled server cannot hang the reminder scheduler loop.
	_ = conn.SetDeadline(time.Now().Add(30 * time.Second))
	stopWatch := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.Close()
		case <-stopWatch:
		}
	}()
	defer close(stopWatch)
	c, err := smtp.NewClient(conn, cfg.Host)
	if err != nil {
		return "", "smtp_error", fmt.Errorf("smtp client: %w", err)
	}
	client = c
	defer client.Close()
	if cfg.TLSMode != "tls" && cfg.TLSMode != "none" {
		if ok, _ := client.Extension("STARTTLS"); !ok {
			return "", "smtp_tls_error", fmt.Errorf("smtp server does not support STARTTLS")
		}
		if err := client.StartTLS(tlsCfg); err != nil {
			return "", "smtp_tls_error", fmt.Errorf("smtp starttls: %w", err)
		}
	}
	if cfg.Username != "" {
		auth := smtp.PlainAuth("", cfg.Username, cfg.Password, cfg.Host)
		if err := client.Auth(auth); err != nil {
			return "", "smtp_auth_error", fmt.Errorf("smtp auth: %w", err)
		}
	}
	if err := client.Mail(extractAddr(fromAddr)); err != nil {
		return "", "smtp_error", fmt.Errorf("smtp mail from: %w", err)
	}
	if err := client.Rcpt(to); err != nil {
		return "", "smtp_error", fmt.Errorf("smtp rcpt to: %w", err)
	}
	w, err := client.Data()
	if err != nil {
		return "", "smtp_error", fmt.Errorf("smtp data: %w", err)
	}
	fromHeader := fromAddr
	if strings.TrimSpace(fromName) != "" {
		fromHeader = mime.QEncoding.Encode("utf-8", fromName) + " <" + extractAddr(fromAddr) + ">"
	}
	msgID := fmt.Sprintf("<yice-%s-%d@yice.local>", sanitizeHeader(jobID), attempt)
	if jobID == "" || jobID == "test" {
		msgID = fmt.Sprintf("<yice-test-%d@yice.local>", time.Now().UnixNano())
	}
	var buf bytes.Buffer
	buf.WriteString("From: " + sanitizeHeader(fromHeader) + "\r\n")
	buf.WriteString("To: " + sanitizeHeader(to) + "\r\n")
	buf.WriteString("Subject: " + mime.QEncoding.Encode("utf-8", sanitizeHeader(subject)) + "\r\n")
	buf.WriteString("Date: " + time.Now().Format(time.RFC1123Z) + "\r\n")
	buf.WriteString("Message-ID: " + msgID + "\r\n")
	buf.WriteString("MIME-Version: 1.0\r\n")
	buf.WriteString("Content-Type: text/plain; charset=utf-8\r\n")
	buf.WriteString("Content-Transfer-Encoding: 8bit\r\n\r\n")
	buf.WriteString(strings.ReplaceAll(body, "\n", "\r\n"))
	if _, err := w.Write(buf.Bytes()); err != nil {
		w.Close()
		return "", "smtp_error", fmt.Errorf("smtp write: %w", err)
	}
	if err := w.Close(); err != nil {
		return "", "smtp_error", fmt.Errorf("smtp close: %w", err)
	}
	_ = client.Quit()
	return msgID, "", nil
}

func extractAddr(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndex(s, "<"); i >= 0 {
		if j := strings.Index(s[i:], ">"); j > 0 {
			return strings.TrimSpace(s[i+1 : i+j])
		}
	}
	return s
}

// BarkChannel pushes reminders to Bark devices.
type BarkChannel struct {
	Store      *store.Store
	HTTPClient *http.Client
}

func (c *BarkChannel) client() *http.Client {
	if c.HTTPClient != nil {
		return c.HTTPClient
	}
	return &http.Client{
		Timeout: 10 * time.Second,
		// Never follow redirects: the server URL is user-supplied and following
		// a redirect would allow SSRF pivots beyond the configured endpoint.
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func (c *BarkChannel) Send(ctx context.Context, device *store.BarkDevice, title, body string) (string, string, error) {
	if device == nil || !device.Enabled || strings.TrimSpace(device.ServerURL) == "" || strings.TrimSpace(device.DeviceKey) == "" {
		return "", "bark_not_configured", fmt.Errorf("bark device is not configured")
	}
	payload := map[string]any{
		"device_key": device.DeviceKey,
		"title":      title,
		"body":       body,
		"group":      "yice",
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return "", "bark_error", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(device.ServerURL, "/")+"/push", bytes.NewReader(b))
	if err != nil {
		return "", "bark_error", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.client().Do(req)
	if err != nil {
		c.Store.RecordBarkResult(ctx, device.OwnerID, device.ID, false, "bark_network_error")
		return "", "bark_network_error", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		c.Store.RecordBarkResult(ctx, device.OwnerID, device.ID, false, fmt.Sprintf("bark_http_%d", resp.StatusCode))
		return "", "bark_http_error", fmt.Errorf("bark status %d", resp.StatusCode)
	}
	var parsed struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}
	if json.Unmarshal(raw, &parsed) == nil && parsed.Code != 0 && parsed.Code != 200 {
		c.Store.RecordBarkResult(ctx, device.OwnerID, device.ID, false, "bark_api_error")
		return "", "bark_api_error", fmt.Errorf("bark code %d", parsed.Code)
	}
	c.Store.RecordBarkResult(ctx, device.OwnerID, device.ID, true, "")
	return "bark", "", nil
}

func (c *BarkChannel) SendTest(ctx context.Context, device *store.BarkDevice) error {
	_, _, err := c.Send(ctx, device, "一册测试", "这是一条来自一册的 Bark 测试消息。")
	return err
}
