package core

import (
	"context"
	"crypto/tls"
	"net"
	"net/url"
	"strings"
	"time"
)

// prewarmGateway asynchronously resolves and opens a short-lived connection to
// the model gateway host so DNS/TCP/TLS setup can overlap with runtime startup.
// It is best-effort: any error is ignored and it never blocks agent creation.
func prewarmGateway(ctx context.Context, baseURL string) {
	u, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || u.Host == "" {
		return
	}
	host := u.Hostname()
	port := u.Port()
	if port == "" {
		if strings.EqualFold(u.Scheme, "https") {
			port = "443"
		} else {
			port = "80"
		}
	}
	addr := net.JoinHostPort(host, port)
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	dialer := net.Dialer{Timeout: 2 * time.Second, KeepAlive: 30 * time.Second}
	if strings.EqualFold(u.Scheme, "https") {
		conn, err := (&tls.Dialer{NetDialer: &dialer, Config: &tls.Config{
			ServerName: host,
			MinVersion: tls.VersionTLS12,
		}}).DialContext(ctx, "tcp", addr)
		if err == nil {
			_ = conn.Close()
		}
		return
	}
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err == nil {
		_ = conn.Close()
	}
}
