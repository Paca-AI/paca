package plugin

import (
	"context"
	"net"
	"net/smtp"
	"strings"
	"testing"
)

func TestDialAndSendSMTP_BlocksPrivateTargets(t *testing.T) {
	// A live loopback listener proves the block happens before any connect.
	var lc net.ListenConfig
	ln, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	accepted := make(chan struct{}, 1)
	go func() {
		if c, err := ln.Accept(); err == nil {
			accepted <- struct{}{}
			_ = c.Close()
		}
	}()
	loopPort := ln.Addr().(*net.TCPAddr).Port

	for _, tc := range []struct {
		host string
		port int
		tls  bool
	}{
		{"127.0.0.1", loopPort, false},
		{"127.0.0.1", loopPort, true},
		{"localhost", loopPort, false},
		{"169.254.169.254", 80, false},
		{"10.0.0.1", 6379, false},
		{"::1", loopPort, false},
		{"::ffff:127.0.0.1", loopPort, false},
	} {
		err := dialAndSendSMTP(context.Background(), smtpSendRequest{
			Host: tc.host, Port: tc.port, UseTLS: tc.tls,
			From: "a@example.com", To: "b@example.com", TextBody: "x",
		})
		if err == nil || !strings.Contains(err.Error(), "private/internal") {
			t.Errorf("%s:%d tls=%v: want private/internal block, got %v", tc.host, tc.port, tc.tls, err)
		}
	}
	select {
	case <-accepted:
		t.Fatal("listener received a connection; guard was bypassed")
	default:
	}
}

func TestSmtpAuthFor_PicksAdvertisedMechanism(t *testing.T) {
	// Azure Communication Services advertises only LOGIN/XOAUTH2; a PLAIN-only
	// assumption is what broke the send with "Unrecognized authentication type".
	for _, tc := range []struct {
		name     string
		mech     []string
		wantErr  bool
		wantKind string
	}{
		{"plain preferred when offered", []string{"PLAIN", "LOGIN"}, false, "plain"},
		{"login only", []string{"LOGIN", "XOAUTH2"}, false, "login"},
		{"login after starttls advertisement", []string{"LOGIN"}, false, "login"},
		{"xoauth2 only is unsupported", []string{"XOAUTH2"}, true, ""},
		{"nothing advertised", nil, true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			auth, err := smtpAuthFor(tc.mech, "user", "secret", "smtp.example.com")
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected an error for mechanisms %v", tc.mech)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			_, isLogin := auth.(*loginAuth)
			if got := map[bool]string{true: "login", false: "plain"}[isLogin]; got != tc.wantKind {
				t.Fatalf("mechanism = %s, want %s", got, tc.wantKind)
			}
		})
	}
}

func TestLoginAuth_AnswersChallengesInOrder(t *testing.T) {
	auth := &loginAuth{username: "user", password: "secret"}
	mech, initial, err := auth.Start(&smtp.ServerInfo{Name: "smtp.example.com", TLS: true})
	if err != nil || mech != "LOGIN" || initial != nil {
		t.Fatalf("Start = %q, %v, %v; want LOGIN, nil, nil", mech, initial, err)
	}
	answer, err := auth.Next([]byte("Username:"), true)
	if err != nil || string(answer) != "user" {
		t.Fatalf("username challenge = %q, %v", answer, err)
	}
	answer, err = auth.Next([]byte("Password:"), true)
	if err != nil || string(answer) != "secret" {
		t.Fatalf("password challenge = %q, %v", answer, err)
	}
	if _, err := auth.Next(nil, false); err != nil {
		t.Fatalf("final call should be a no-op, got %v", err)
	}
	if _, _, err := auth.Start(&smtp.ServerInfo{Name: "smtp.example.com"}); err == nil {
		t.Fatalf("credentials must not be offered on an unencrypted connection")
	}
	if _, _, err := auth.Start(&smtp.ServerInfo{Name: "localhost"}); err != nil {
		t.Fatalf("loopback needs no TLS, got %v", err)
	}
	if answer, err := auth.Next([]byte("Password again:"), true); err == nil {
		t.Fatalf("unexpected challenge answered with %q; want an error", answer)
	}
}

func TestSMTPSendRequestValidate_RejectsHeaderInjectionAndNonBareAddresses(t *testing.T) {
	base := func() smtpSendRequest {
		return smtpSendRequest{
			Host:     "smtp.example.com",
			Port:     587,
			From:     "sender@example.com",
			To:       "recipient@example.com",
			TextBody: "hello",
		}
	}

	if err := base().validate(); err != nil {
		t.Fatalf("valid bare addresses rejected: %v", err)
	}

	badAddrs := []struct {
		name string
		addr string
	}{
		{"crlf in comment", "a@example.com (\r\nBcc: victim@example.com)"},
		{"lf in comment", "a@example.com (\nBcc: victim@example.com)"},
		{"display name", "Alice <a@example.com>"},
		{"angle brackets", "<a@example.com>"},
		{"trailing comment", "a@example.com (note)"},
	}

	for _, tc := range badAddrs {
		t.Run("from_"+tc.name, func(t *testing.T) {
			req := base()
			req.From = tc.addr
			if err := req.validate(); err == nil {
				t.Fatalf("expected validate() to reject From=%q", tc.addr)
			}
		})
		t.Run("to_"+tc.name, func(t *testing.T) {
			req := base()
			req.To = tc.addr
			if err := req.validate(); err == nil {
				t.Fatalf("expected validate() to reject To=%q", tc.addr)
			}
		})
	}
}

// GHSA-q6g7-6rw4-r4ff MED-11: a plugin names the destination, so only mail
// ports may be dialed.
func TestCheckSMTPPort(t *testing.T) {
	defaults := &Runtime{}
	for _, port := range []int{25, 465, 587, 2525} {
		if err := defaults.checkSMTPPort(port); err != nil {
			t.Errorf("default port %d refused: %v", port, err)
		}
	}
	for _, port := range []int{-1, 22, 80, 443, 1025, 5432, 6379, 65536 + 25} {
		if err := defaults.checkSMTPPort(port); err == nil {
			t.Errorf("port %d allowed by default", port)
		}
	}

	// The operator's list replaces the default one.
	custom := &Runtime{services: HostServices{SMTPPorts: []int{1025}}}
	if err := custom.checkSMTPPort(1025); err != nil {
		t.Errorf("configured port refused: %v", err)
	}
	if err := custom.checkSMTPPort(587); err == nil {
		t.Error("port 587 allowed though the operator did not list it")
	}
}
