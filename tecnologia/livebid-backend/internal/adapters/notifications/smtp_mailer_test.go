package notifications_test

import (
	"bufio"
	"context"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/fxrl01/livebid-backend/internal/adapters/notifications"
)

func TestSMTPMailerSandboxAndLiveDispatch(t *testing.T) {
	sandbox := notifications.NewSMTPMailer(notifications.SMTPConfig{})
	if sandbox.IsConfigured() || sandbox.ProviderSummary() != "SANDBOX_ASISTIDO" {
		t.Fatalf("expected unconfigured sandbox mailer, got %s", sandbox.ProviderSummary())
	}
	mode, err := sandbox.SendVerificationCode(context.Background(), "ana@livebid.pe", "Ana", "123456")
	if err != nil || mode != "SANDBOX_ASISTIDO" {
		t.Fatalf("expected sandbox dispatch success, mode=%s err=%v", mode, err)
	}

	// Servidor SMTP local mínimo en memoria para validar protocolo y formato @domain #code
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen local smtp: %v", err)
	}
	defer ln.Close()

	received := make(chan string, 1)
	go func() {
		conn, aErr := ln.Accept()
		if aErr != nil {
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
		_, _ = conn.Write([]byte("220 localhost ESMTP\r\n"))
		sc := bufio.NewScanner(conn)
		inData := false
		var body strings.Builder
		for sc.Scan() {
			line := sc.Text()
			if inData {
				if line == "." {
					inData = false
					_, _ = conn.Write([]byte("250 2.0.0 Queued\r\n"))
					received <- body.String()
					continue
				}
				body.WriteString(line + "\n")
				continue
			}
			upper := strings.ToUpper(line)
			switch {
			case strings.HasPrefix(upper, "EHLO"), strings.HasPrefix(upper, "HELO"):
				_, _ = conn.Write([]byte("250-localhost\r\n250 OK\r\n"))
			case strings.HasPrefix(upper, "MAIL FROM:"):
				_, _ = conn.Write([]byte("250 OK\r\n"))
			case strings.HasPrefix(upper, "RCPT TO:"):
				_, _ = conn.Write([]byte("250 OK\r\n"))
			case strings.HasPrefix(upper, "DATA"):
				inData = true
				_, _ = conn.Write([]byte("354 End data with <CR><LF>.<CR><LF>\r\n"))
			case strings.HasPrefix(upper, "QUIT"):
				_, _ = conn.Write([]byte("221 Bye\r\n"))
				return
			default:
				_, _ = conn.Write([]byte("250 OK\r\n"))
			}
		}
	}()

	host, port, _ := net.SplitHostPort(ln.Addr().String())
	liveMailer := notifications.NewSMTPMailer(notifications.SMTPConfig{
		Host:        host,
		Port:        port,
		FromAddress: "verificacion@subastaslive.me",
		AppDomain:   "subastaslive.me",
	})
	if !liveMailer.IsConfigured() {
		t.Fatal("expected configured SMTP mailer")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	sentMode, err := liveMailer.SendVerificationCode(ctx, "postor@livebid.pe", "Carlos", "654321")
	if err != nil || sentMode != "SMTP" {
		t.Fatalf("expected SMTP send success, mode=%s err=%v", sentMode, err)
	}

	rawMsg := <-received
	if !strings.Contains(rawMsg, "@subastaslive.me #654321") {
		t.Fatalf("expected origin-bound OTP token in email body, got:\n%s", rawMsg)
	}
}
