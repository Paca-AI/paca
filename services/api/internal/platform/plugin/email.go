package plugin

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/mail"
	"net/smtp"
	"slices"
	"strings"
	"time"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"

	plugindom "github.com/Paca-AI/api/internal/domain/plugin"
	"github.com/Paca-AI/api/internal/platform/netguard"
)

// -------------------------------------------------------------------------
// Outbound SMTP send function
// -------------------------------------------------------------------------

// smtpDialTimeout bounds how long send_email waits to connect + hand off
// the message before giving up, so a slow/unreachable mail server can't
// stall a plugin call indefinitely.
const smtpDialTimeout = 15 * time.Second

// defaultSMTPPorts are the ports send_email may dial unless the operator names
// others: relay (25), implicit TLS (465), submission (587) and the common
// alternative submission port (2525).
var defaultSMTPPorts = []int{25, 465, 587, 2525}

// checkSMTPPort refuses a port that is not a mail port. The plugin names the
// destination, so without this send_email is a TCP/TLS connector to any
// service on any public host.
func (r *Runtime) checkSMTPPort(port int) error {
	allowed := r.services.SMTPPorts
	if len(allowed) == 0 {
		allowed = defaultSMTPPorts
	}
	if slices.Contains(allowed, port) {
		return nil
	}
	return fmt.Errorf("port %d is not an allowed SMTP port %v; the operator can change the list with PLUGIN_SMTP_ALLOWED_PORTS", port, allowed)
}

// smtpSendRequest is the JSON payload a plugin sends to paca.send_email.
type smtpSendRequest struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Username string `json:"username"`
	Password string `json:"password"`
	// UseTLS selects implicit TLS on connect (typically port 465). When
	// false, the host still opportunistically upgrades via STARTTLS
	// (typically port 587/25) if the server offers it.
	UseTLS   bool   `json:"use_tls"`
	From     string `json:"from"`
	FromName string `json:"from_name"`
	To       string `json:"to"`
	ToName   string `json:"to_name"`
	Subject  string `json:"subject"`
	HTMLBody string `json:"html_body"`
	TextBody string `json:"text_body"`
}

func validateBareAddress(raw string) error {
	if strings.ContainsAny(raw, "\r\n") {
		return fmt.Errorf("must not contain CR or LF")
	}
	addr, err := mail.ParseAddress(raw)
	if err != nil {
		return err
	}
	if addr.Name != "" || addr.Address != raw {
		return fmt.Errorf("must be a bare email address")
	}
	return nil
}

func (req smtpSendRequest) validate() error {
	if req.Host == "" || req.Port == 0 {
		return fmt.Errorf("host and port are required")
	}
	if req.From == "" || req.To == "" {
		return fmt.Errorf("from and to are required")
	}
	// From/To are written verbatim into MIME headers and passed as-is to
	// the SMTP envelope (MAIL FROM/RCPT TO); requiring a bare addr-spec
	// without CR/LF, comments, or display names prevents header/command
	// injection and malformed envelope addresses.
	if err := validateBareAddress(req.From); err != nil {
		return fmt.Errorf("invalid from address: %w", err)
	}
	if err := validateBareAddress(req.To); err != nil {
		return fmt.Errorf("invalid to address: %w", err)
	}
	if req.HTMLBody == "" && req.TextBody == "" {
		return fmt.Errorf("html_body or text_body is required")
	}
	return nil
}

// registerEmailFunction adds paca.send_email to the host module builder.
// This is the only way a WASM plugin can reach outside the sandbox other
// than paca.fetch (HTTPS to an allowlisted domain) — genuine SMTP requires a
// raw TCP/TLS socket, which WASI does not expose to guests, so the host
// dials it directly, unsandboxed, on the plugin's behalf. The host/port come
// from the plugin's request JSON, so they are untrusted: the dial goes
// through netguard (private/loopback/link-local/metadata IPs are refused) and
// is limited to mail ports (checkSMTPPort),
// and the capability is additionally restricted to plugins that explicitly
// declare the "email.send" permission in their manifest.
func (r *Runtime) registerEmailFunction(b wazero.HostModuleBuilder, p plugindom.Plugin) {
	// paca.send_email(reqPtr, reqLen, resPtrPtr, resLenPtr)
	// Request JSON: smtpSendRequest.
	// Response JSON: {"error":""} on success, {"error":"<msg>"} on failure.
	b.NewFunctionBuilder().
		WithGoModuleFunction(api.GoModuleFunc(func(ctx context.Context, m api.Module, stack []uint64) {
			writeBack := func(ptrLen []uint64) {
				m.Memory().WriteUint32Le(uint32(stack[2]), uint32(ptrLen[0]))
				m.Memory().WriteUint32Le(uint32(stack[3]), uint32(ptrLen[1]))
			}
			// writeErr reports a failure to the plugin and, when the send is part
			// of handling an event, to the event dispatcher (see sendOutcomes).
			writeErr := func(err error) {
				recordSendFailure(ctx, err)
				writeBack(writeJSONResult(ctx, m, map[string]string{"error": err.Error()}))
			}
			// bad is a failure of the request itself, which retrying cannot fix.
			bad := func(msg string) { writeErr(&permanentSendError{msg: msg}) }

			if !hasApprovedPermission(p, plugindom.PermissionSendEmail) {
				bad("send_email: the email.send permission is not declared in the plugin manifest or not approved by an administrator")
				return
			}

			reqBytes, err := readFromMemory(m, stack[0], stack[1])
			if err != nil {
				bad("send_email: read request: " + err.Error())
				return
			}
			var req smtpSendRequest
			if err := json.Unmarshal(reqBytes, &req); err != nil {
				bad("send_email: decode request: " + err.Error())
				return
			}
			if err := req.validate(); err != nil {
				bad("send_email: " + err.Error())
				return
			}
			if err := r.checkSMTPPort(req.Port); err != nil {
				bad("send_email: " + err.Error())
				return
			}

			sendCtx, cancel := context.WithTimeout(ctx, smtpDialTimeout)
			defer cancel()
			if err := dialAndSendSMTP(sendCtx, req); err != nil {
				writeErr(err)
				return
			}
			writeBack(writeJSONResult(ctx, m, map[string]string{"error": ""}))
		}), []api.ValueType{api.ValueTypeI64, api.ValueTypeI64, api.ValueTypeI64, api.ValueTypeI64}, nil).
		Export("send_email")
}

// hasPermission reports whether want is present in perms.
// hasApprovedPermission reports whether p's manifest declares a privileged
// permission and an administrator approved it.
func hasApprovedPermission(p plugindom.Plugin, want string) bool {
	return hasPermission(p.Manifest.Permissions, want) && slices.Contains(p.GrantedConfigKeys, want)
}

func hasPermission(perms []string, want string) bool {
	for _, p := range perms {
		if p == want {
			return true
		}
	}
	return false
}

// smtpDialContext opens the TCP connection for send_email. It defaults to
// netguard.SafeDialContext so a plugin-supplied host can never reach
// loopback, link-local/cloud-metadata or other private/internal addresses
// (the same protection paca.fetch gets). Overridable in tests only.
var smtpDialContext = netguard.SafeDialContext

// dialAndSendSMTP connects to req.Host:req.Port and sends the message via
// the standard SMTP conversation (EHLO, optional STARTTLS, optional AUTH,
// MAIL FROM/RCPT TO/DATA). Uses only the standard library: net/smtp plus
// crypto/tls for both the implicit-TLS (port 465 style) and STARTTLS
// (port 587/25 style) cases.
func dialAndSendSMTP(ctx context.Context, req smtpSendRequest) error {
	addr := net.JoinHostPort(req.Host, fmt.Sprintf("%d", req.Port))

	// Dial through the SSRF guard (resolve, reject private IPs, connect to
	// the validated IP), then layer implicit TLS on top when requested.
	conn, err := smtpDialContext(ctx, "tcp", addr)
	if err != nil {
		return fmt.Errorf("send_email: dial %s: %w", addr, err)
	}
	defer func() { _ = conn.Close() }()

	if req.UseTLS {
		tlsConn := tls.Client(conn, &tls.Config{ServerName: req.Host})
		if err := tlsConn.HandshakeContext(ctx); err != nil {
			return fmt.Errorf("send_email: tls handshake %s: %w", addr, err)
		}
		conn = tlsConn
	}

	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}

	client, err := smtp.NewClient(conn, req.Host)
	if err != nil {
		return fmt.Errorf("send_email: smtp handshake: %w", err)
	}
	defer func() { _ = client.Close() }()

	if !req.UseTLS {
		if ok, _ := client.Extension("STARTTLS"); ok {
			if err := client.StartTLS(&tls.Config{ServerName: req.Host}); err != nil {
				return fmt.Errorf("send_email: starttls: %w", err)
			}
		}
	}

	if req.Username != "" {
		// Negotiate from what the server advertises. net/smtp's PlainAuth
		// sends AUTH PLAIN unconditionally, so a server that accepts only
		// LOGIN (Azure Communication Services, some Exchange relays) rejects
		// the handshake with "504 5.7.4 Unrecognized authentication type".
		auth, err := smtpAuthFor(advertisedMechanisms(client), req.Username, req.Password, req.Host)
		if err != nil {
			return fmt.Errorf("send_email: auth: %w", err)
		}
		if err := client.Auth(auth); err != nil {
			return fmt.Errorf("send_email: auth: %w", err)
		}
	}

	if err := client.Mail(req.From); err != nil {
		return fmt.Errorf("send_email: MAIL FROM: %w", err)
	}
	if err := client.Rcpt(req.To); err != nil {
		return fmt.Errorf("send_email: RCPT TO: %w", err)
	}

	wc, err := client.Data()
	if err != nil {
		return fmt.Errorf("send_email: DATA: %w", err)
	}
	if _, err := wc.Write(buildMIMEMessage(req)); err != nil {
		_ = wc.Close()
		return fmt.Errorf("send_email: write message: %w", err)
	}
	if err := wc.Close(); err != nil {
		return fmt.Errorf("send_email: close message: %w", err)
	}

	return client.Quit()
}

// advertisedMechanisms returns the AUTH mechanisms the server listed in its
// EHLO response, upper-cased (net/smtp exposes the raw EHLO parameter line).
func advertisedMechanisms(client *smtp.Client) []string {
	ok, params := client.Extension("AUTH")
	if !ok {
		return nil
	}
	return strings.Fields(strings.ToUpper(params))
}

// smtpAuthFor picks an smtp.Auth the server actually supports, trying PLAIN
// before LOGIN regardless of advertisement order. LOGIN is needed because it
// is the only mechanism Azure Communication Services (and some Exchange
// relays) accept.
// Returns an error naming the advertised set rather than letting net/smtp
// fail later with a bare "unrecognized authentication type".
func smtpAuthFor(mechanisms []string, username, password, host string) (smtp.Auth, error) {
	for _, want := range []string{"PLAIN", "LOGIN"} {
		for _, mech := range mechanisms {
			if mech != want {
				continue
			}
			if want == "PLAIN" {
				return smtp.PlainAuth("", username, password, host), nil
			}
			return &loginAuth{username: username, password: password}, nil
		}
	}
	if len(mechanisms) == 0 {
		return nil, fmt.Errorf("server advertises no AUTH mechanism")
	}
	return nil, fmt.Errorf("no supported AUTH mechanism (server offers %s)", strings.Join(mechanisms, ", "))
}

// loginAuth implements the AUTH LOGIN handshake net/smtp does not ship: the
// server prompts for the username, then the password, each as a base64
// challenge. Start returns "LOGIN" so net/smtp issues AUTH LOGIN without an
// initial response.
type loginAuth struct {
	username string
	password string
}

func (a *loginAuth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	// Mirror smtp.PlainAuth: never put credentials on a link that was never
	// encrypted. STARTTLS is opportunistic in dialAndSendSMTP, so a server
	// that does not advertise it would otherwise receive the password in the
	// clear.
	if !server.TLS && !isLocalhost(server.Name) {
		return "", nil, errors.New("unencrypted connection")
	}
	return "LOGIN", nil, nil
}

// isLocalhost mirrors net/smtp's unexported helper: loopback needs no TLS
// because the traffic never leaves the host.
func isLocalhost(name string) bool {
	return name == "localhost" || name == "127.0.0.1" || name == "::1"
}

func (a *loginAuth) Next(fromServer []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}
	switch strings.ToLower(strings.TrimSpace(string(fromServer))) {
	case "username:", "user name:":
		return []byte(a.username), nil
	case "password:":
		return []byte(a.password), nil
	default:
		// Never echo the challenge: a misbehaving server could ask for the
		// password twice and the answer would leak into logs.
		return nil, fmt.Errorf("unexpected AUTH LOGIN challenge")
	}
}

// buildMIMEMessage renders a minimal RFC 5322 message with a
// multipart/alternative text+HTML body (or a single part when only one is
// supplied).
func buildMIMEMessage(req smtpSendRequest) []byte {
	var buf bytes.Buffer

	from := req.From
	if req.FromName != "" {
		from = fmt.Sprintf("%s <%s>", mime.QEncoding.Encode("utf-8", req.FromName), req.From)
	}
	to := req.To
	if req.ToName != "" {
		to = fmt.Sprintf("%s <%s>", mime.QEncoding.Encode("utf-8", req.ToName), req.To)
	}

	fmt.Fprintf(&buf, "From: %s\r\n", from)
	fmt.Fprintf(&buf, "To: %s\r\n", to)
	fmt.Fprintf(&buf, "Subject: %s\r\n", mime.QEncoding.Encode("utf-8", req.Subject))
	fmt.Fprintf(&buf, "Date: %s\r\n", time.Now().Format(time.RFC1123Z))
	fmt.Fprintf(&buf, "MIME-Version: 1.0\r\n")

	switch {
	case req.HTMLBody != "" && req.TextBody != "":
		boundary := "paca-" + randomBoundary()
		fmt.Fprintf(&buf, "Content-Type: multipart/alternative; boundary=%q\r\n\r\n", boundary)
		fmt.Fprintf(&buf, "--%s\r\n", boundary)
		fmt.Fprintf(&buf, "Content-Type: text/plain; charset=\"utf-8\"\r\nContent-Transfer-Encoding: 8bit\r\n\r\n%s\r\n\r\n", req.TextBody)
		fmt.Fprintf(&buf, "--%s\r\n", boundary)
		fmt.Fprintf(&buf, "Content-Type: text/html; charset=\"utf-8\"\r\nContent-Transfer-Encoding: 8bit\r\n\r\n%s\r\n\r\n", req.HTMLBody)
		fmt.Fprintf(&buf, "--%s--\r\n", boundary)
	case req.HTMLBody != "":
		fmt.Fprintf(&buf, "Content-Type: text/html; charset=\"utf-8\"\r\nContent-Transfer-Encoding: 8bit\r\n\r\n%s\r\n", req.HTMLBody)
	default:
		fmt.Fprintf(&buf, "Content-Type: text/plain; charset=\"utf-8\"\r\nContent-Transfer-Encoding: 8bit\r\n\r\n%s\r\n", req.TextBody)
	}

	return buf.Bytes()
}

// randomBoundary returns a random hex string suitable for a MIME boundary.
func randomBoundary() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
