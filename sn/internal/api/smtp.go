package api

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"html"
	"net"
	"net/http"
	"net/smtp"
	"net/url"
	"strings"
	"time"
)

// smtp.go implements the outbound mail relay used for the admin "send a test
// email" feature and (in a future phase) account verification. It deliberately
// uses only the standard library (net/smtp + crypto/tls) so the binary adds no
// new dependencies. Two transports are supported:
//   - STARTTLS (default, port 587): open a plain connection, then upgrade.
//   - Implicit TLS / SMTPS (port 465): open an already-TLS connection.
//
// Passwords are never logged; only the host:port and the outcome are reported.

// smtpClient is a minimal, transport-aware SMTP sender.
type smtpClient struct {
	host        string
	port        int
	username    string
	password    string
	from        string
	startTLS    bool
	implicitTLS bool
	timeout     time.Duration
}

// targetHost returns the host string used for dialing, keeping bracketed IPv6
// addresses intact while stripping an embedded port (the client dials
// host:port itself, so a host:port in the config must not be double-suffixed).
func (c *smtpClient) targetHost() string {
	host := strings.TrimSpace(c.host)
	if host == "" {
		return ""
	}
	if strings.HasPrefix(host, "[") {
		// Bracketed IPv6, possibly with a :port after the closing bracket.
		if i := strings.Index(host, "]"); i > 0 {
			if strings.Contains(host[i+1:], ":") {
				host = host[:i+1] // keep the [..] part, drop any trailing port
			}
		}
		return host
	}
	// A bare IPv6 literal without brackets is not dialable; wrap it.
	if strings.Count(host, ":") >= 2 && !strings.Contains(host, ".") {
		return "[" + host + "]"
	}
	// If the user typed host:port, drop the port (we re-append it).
	if h, _, err := net.SplitHostPort(host); err == nil {
		return h
	}
	return host
}

func (c *smtpClient) addr() string {
	return net.JoinHostPort(c.targetHost(), fmt.Sprintf("%d", c.port))
}

func (c *smtpClient) tlsConfig() *tls.Config {
	return &tls.Config{ServerName: c.targetHost(), MinVersion: tls.VersionTLS12}
}

func (c *smtpClient) auth() (smtp.Auth, bool) {
	if c.username != "" && c.password != "" {
		return smtp.PlainAuth("", c.username, c.password, c.targetHost()), true
	}
	return nil, false
}

// newSMTPClient validates and normalizes the configuration into a client.
func newSMTPClient(host string, port int, username, password, from string, startTLS, implicitTLS bool) (*smtpClient, error) {
	h := strings.TrimSpace(host)
	if h == "" {
		return nil, errors.New("SMTP host is not configured")
	}
	if port <= 0 {
		if implicitTLS {
			port = 465
		} else {
			port = 587
		}
	}
	if port < 1 || port > 65535 {
		return nil, errors.New("SMTP port out of range")
	}
	f := strings.TrimSpace(from)
	if f == "" {
		f = "no-reply@sn-verify.io"
	}
	return &smtpClient{
		host:        h,
		port:        port,
		username:    strings.TrimSpace(username),
		password:    password,
		from:        f,
		startTLS:    startTLS,
		implicitTLS: implicitTLS,
		timeout:     10 * time.Second,
	}, nil
}

// open establishes a transport connection (plain / STARTTLS / SMTPS) and
// returns a ready-to-use SMTP client plus a closer.
func (c *smtpClient) open(ctx context.Context) (*smtp.Client, func(), error) {
	dialer := net.Dialer{Timeout: c.timeout}
	addr := c.addr()
	host := c.targetHost()

	if c.implicitTLS {
		rawConn, err := tls.DialWithDialer(&dialer, "tcp", addr, c.tlsConfig())
		if err != nil {
			return nil, nil, fmt.Errorf("TLS connect to %s failed: %w", addr, err)
		}
		_ = rawConn.SetDeadline(time.Now().Add(c.timeout))
		client, err := smtp.NewClient(rawConn, host)
		if err != nil {
			rawConn.Close()
			return nil, nil, fmt.Errorf("SMTP handshake failed: %w", err)
		}
		return client, func() { _ = client.Close() }, nil
	}

	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, nil, fmt.Errorf("connect to %s failed: %w", addr, err)
	}
	_ = conn.SetDeadline(time.Now().Add(c.timeout))
	client, err := smtp.NewClient(conn, host)
	if err != nil {
		conn.Close()
		return nil, nil, fmt.Errorf("SMTP handshake failed: %w", err)
	}
	if c.startTLS {
		if err := client.StartTLS(c.tlsConfig()); err != nil {
			client.Close()
			return nil, nil, fmt.Errorf("STARTTLS failed: %w", err)
		}
	}
	return client, func() { _ = client.Close() }, nil
}

// test performs dial + (optional STARTTLS) + (optional AUTH) + QUIT without
// sending a message. It is what the admin "Test connection" button runs.
func (c *smtpClient) test(ctx context.Context) error {
	client, closeFn, err := c.open(ctx)
	if err != nil {
		return err
	}
	defer closeFn()

	if auth, ok := c.auth(); ok {
		if err := client.Auth(auth); err != nil {
			return fmt.Errorf("SMTP authentication failed (check username/password): %w", err)
		}
	}
	if err := client.Quit(); err != nil {
		return fmt.Errorf("QUIT failed: %w", err)
	}
	return nil
}

// send delivers a text + html email to the given recipient using the configured
// envelope sender. It is what "Send test email" runs.
func (c *smtpClient) send(ctx context.Context, to, subject, textBody, htmlBody string) error {
	to = strings.TrimSpace(to)
	if !strings.Contains(to, "@") {
		return fmt.Errorf("invalid recipient address")
	}
	client, closeFn, err := c.open(ctx)
	if err != nil {
		return err
	}
	defer closeFn()

	if auth, ok := c.auth(); ok {
		if err := client.Auth(auth); err != nil {
			return fmt.Errorf("SMTP authentication failed: %w", err)
		}
	}
	if err := client.Mail(c.from); err != nil {
		return fmt.Errorf("MAIL FROM rejected: %w", err)
	}
	if err := client.Rcpt(to); err != nil {
		return fmt.Errorf("RCPT TO rejected: %w", err)
	}
	w, err := client.Data()
	if err != nil {
		return err
	}
	msg := buildMIME(c.from, to, subject, textBody, htmlBody)
	if _, err := w.Write([]byte(msg)); err != nil {
		_ = w.Close()
		return fmt.Errorf("writing message failed: %w", err)
	}
	return w.Close()
}

// buildMIME assembles a multipart/alternative message (text/plain + text/html)
// with RFC 2045 base64-encoded bodies so arbitrary UTF-8 content is safe.
func buildMIME(from, to, subject, textBody, htmlBody string) string {
	boundary := "sn-boundary-" + randomHex(8)
	var sb strings.Builder
	sb.WriteString("MIME-Version: 1.0\r\n")
	sb.WriteString("Date: " + time.Now().UTC().Format(time.RFC1123Z) + "\r\n")
	sb.WriteString("From: " + from + "\r\n")
	sb.WriteString("To: " + to + "\r\n")
	sb.WriteString("Subject: =?UTF-8?B?" + base64.StdEncoding.EncodeToString([]byte(subject)) + "?=\r\n")
	sb.WriteString("Content-Type: multipart/alternative; boundary=\"" + boundary + "\"\r\n")
	sb.WriteString("\r\n")
	sb.WriteString("--" + boundary + "\r\n")
	sb.WriteString("Content-Type: text/plain; charset=\"UTF-8\"\r\n")
	sb.WriteString("Content-Transfer-Encoding: base64\r\n\r\n")
	sb.WriteString(base64Fold([]byte(textBody)))
	sb.WriteString("\r\n--" + boundary + "\r\n")
	sb.WriteString("Content-Type: text/html; charset=\"UTF-8\"\r\n")
	sb.WriteString("Content-Transfer-Encoding: base64\r\n\r\n")
	sb.WriteString(base64Fold([]byte(htmlBody)))
	sb.WriteString("\r\n--" + boundary + "--\r\n")
	return sb.String()
}

// base64Fold base64-encodes with 76-character line folding (RFC 2045).
func base64Fold(b []byte) string {
	enc := base64.StdEncoding.EncodeToString(b)
	var sb strings.Builder
	for len(enc) > 76 {
		sb.WriteString(enc[:76])
		sb.WriteString("\r\n")
		enc = enc[76:]
	}
	sb.WriteString(enc)
	return sb.String()
}

// ---------------------------------------------------------------------------
// Admin endpoints: test the relay and send a test message.
// Both require settings:write and are only reachable by administrators.
// ---------------------------------------------------------------------------

// smtpClientFromConfig builds a validated client from the live config, or
// reports the specific misconfiguration.
func (s *Server) smtpClientFromConfig() (*smtpClient, string, bool) {
	cfg := s.cfgMgr.Get()
	c, err := newSMTPClient(cfg.SMTP.Host, cfg.SMTP.Port, cfg.SMTP.Username, cfg.SMTP.Password, cfg.SMTP.From, cfg.SMTP.StartTLS, cfg.SMTP.ImplicitTLS)
	if err != nil {
		return nil, err.Error(), false
	}
	return c, "", true
}

// handleTestSMTPConnection dials the relay, upgrades TLS if configured and
// authenticates, then QUITs. It reports connectivity + credential health without
// sending anything.
func (s *Server) handleTestSMTPConnection(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	client, cfgErr, ok := s.smtpClientFromConfig()
	if !ok {
		s.writeAudit(r, u, "smtp.test", "smtp", "error", "Not configured: "+cfgErr)
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"ok": false, "error": cfgErr, "stage": "config"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	if err := client.test(ctx); err != nil {
		s.writeAudit(r, u, "smtp.test", client.addr(), "error", "Connection test failed: "+err.Error())
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error(), "stage": "connect"})
		return
	}
	s.writeAudit(r, u, "smtp.test", client.addr(), "success", "SMTP connection test succeeded (TLS="+fmtTls(client)+")")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "SMTP connection successful", "transport": fmtTls(client)})
}

// handleSendTestSMTPEmail sends a short test message to a recipient of the
// administrator's choosing, proving the relay can actually deliver mail.
func (s *Server) handleSendTestSMTPEmail(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	var req struct {
		To      string `json:"to"`
		Subject string `json:"subject"`
	}
	if decodeJSON(r, &req) != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid payload"})
		return
	}
	client, cfgErr, ok := s.smtpClientFromConfig()
	if !ok {
		s.writeAudit(r, u, "smtp.send", "smtp", "error", "Not configured: "+cfgErr)
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"ok": false, "error": cfgErr, "stage": "config"})
		return
	}
	if !validEmail(req.To) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Please provide a valid recipient email address"})
		return
	}
	subject := strings.TrimSpace(req.Subject)
	if subject == "" {
		subject = "SN Platform - SMTP test message"
	}
	site := s.cfgMgr.Get().SiteName
	if site == "" {
		site = "SN Anti-Counterfeit Platform"
	}
	now := nowISO()
	textBody := "This is a test email from " + site + ".\n\n" +
		"Your SMTP relay configuration is working correctly.\n\n" +
		"- From: " + client.from + "\n" +
		"- Relay: " + client.addr() + "\n" +
		"- Sent at (UTC): " + now + "\n" +
		"- Sender account: " + u.Username + "\n\n" +
		"You can safely delete this message.\n"
	htmlBody := "<!doctype html><html><body style=\"font-family:system-ui,Segoe UI,Roboto,Helvetica,Arial,sans-serif;color:#0f172a\">" +
		"<div style=\"max-width:560px;margin:0 auto;padding:24px\">" +
		"<div style=\"padding:16px 0;border-bottom:1px solid #e2e8f0\">" +
		"<span style=\"font-size:18px;font-weight:700;color:#1d4ed8\">" + site + "</span></div>" +
		"<h2 style=\"margin:20px 0 8px;font-size:16px\">SMTP test successful</h2>" +
		"<p style=\"margin:0 0 12px;font-size:14px;line-height:1.6;color:#334155\">Your mail relay configuration is working correctly. This message was delivered end-to-end through the configured SMTP server.</p>" +
		"<table style=\"font-size:13px;color:#334155;border-collapse:collapse\">" +
		"<tr><td style=\"padding:4px 12px 4px 0;color:#64748b\">Relay</td><td style=\"font-family:monospace\">" + client.addr() + "</td></tr>" +
		"<tr><td style=\"padding:4px 12px 4px 0;color:#64748b\">Transport</td><td>" + fmtTls(client) + "</td></tr>" +
		"<tr><td style=\"padding:4px 12px 4px 0;color:#64748b\">Sent (UTC)</td><td style=\"font-family:monospace\">" + now + "</td></tr>" +
		"<tr><td style=\"padding:4px 12px 4px 0;color:#64748b\">By</td><td>" + u.Username + "</td></tr>" +
		"</table>" +
		"<p style=\"margin:16px 0 0;font-size:12px;color:#94a3b8\">You can safely delete this message.</p>" +
		"</div></body></html>"

	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	if err := client.send(ctx, req.To, subject, textBody, htmlBody); err != nil {
		s.writeAudit(r, u, "smtp.send", req.To, "error", "Send failed: "+err.Error())
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error(), "stage": "send"})
		return
	}
	s.writeAudit(r, u, "smtp.send", req.To, "success", "Test email sent via "+client.addr())
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "Test email sent", "to": req.To})
}

// sendInvitationEmail delivers a freshly created invitation link to the
// invited address. It returns an error message (empty on success) so the API
// can still return the one-time link for manual copying when mail fails.
func (s *Server) sendInvitationEmail(r *http.Request, u *AuthedRequest, inv OrgInvitation) string {
	cfg := s.cfgMgr.Get()
	if !cfg.SMTP.Enabled {
		s.writeAudit(r, u, "orgs.invite.email", inv.ID, "error", "SMTP relay is disabled")
		return "SMTP relay is disabled; copy the invitation link manually"
	}
	client, cfgErr, ok := s.smtpClientFromConfig()
	if !ok {
		s.writeAudit(r, u, "orgs.invite.email", inv.ID, "error", "Not configured: "+cfgErr)
		return cfgErr
	}
	site := cfg.SiteName
	if site == "" {
		site = "SN Anti-Counterfeit Platform"
	}
	link := requestOrigin(r) + "/?invite=" + url.QueryEscape(inv.Token)
	subject := "You are invited to join " + inv.OrgName + " on " + site
	textBody := "Hello,\n\n" + u.Username + " invited you to join organization " + inv.OrgName +
		" on " + site + " with the role " + inv.Role + ".\n\n" +
		"Open this link to accept the invitation:\n" + link + "\n\n" +
		"The link expires at " + inv.ExpiresAt + " and can be used " + fmt.Sprintf("%d", inv.MaxUses) + " time(s).\n" +
		"If you were not expecting this invitation, you can safely ignore this message.\n"
	htmlBody := "<!doctype html><html><body style=\"font-family:system-ui,Segoe UI,Roboto,Helvetica,Arial,sans-serif;color:#0f172a\">" +
		"<div style=\"max-width:560px;margin:0 auto;padding:24px\">" +
		"<h2 style=\"font-size:18px;margin:0 0 12px\">Organization invitation</h2>" +
		"<p style=\"font-size:14px;line-height:1.6;color:#334155\">" + html.EscapeString(u.Username) +
		" invited you to join <strong>" + html.EscapeString(inv.OrgName) + "</strong> on " +
		html.EscapeString(site) + " with the role <strong>" + html.EscapeString(inv.Role) + "</strong>.</p>" +
		"<p style=\"margin:20px 0\"><a href=\"" + html.EscapeString(link) +
		"\" style=\"display:inline-block;padding:10px 18px;border-radius:8px;background:#1d4ed8;color:#fff;text-decoration:none;font-size:14px\">Accept invitation</a></p>" +
		"<p style=\"font-size:12px;color:#64748b;line-height:1.6\">Or copy this link into your browser:<br>" +
		html.EscapeString(link) + "</p>" +
		"<p style=\"font-size:12px;color:#94a3b8\">Expires: " + html.EscapeString(inv.ExpiresAt) +
		" · Uses: " + fmt.Sprintf("%d", inv.MaxUses) + ". If you were not expecting this, ignore this message.</p>" +
		"</div></body></html>"
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	if err := client.send(ctx, inv.Email, subject, textBody, htmlBody); err != nil {
		s.writeAudit(r, u, "orgs.invite.email", inv.ID, "error", "Send failed: "+err.Error())
		return err.Error()
	}
	s.writeAudit(r, u, "orgs.invite.email", inv.ID, "success", "Invitation email sent via "+client.addr())
	return ""
}

func fmtTls(c *smtpClient) string {
	switch {
	case c.implicitTLS:
		return "SMTPS (implicit TLS)"
	case c.startTLS:
		return "STARTTLS"
	default:
		return "plaintext"
	}
}
