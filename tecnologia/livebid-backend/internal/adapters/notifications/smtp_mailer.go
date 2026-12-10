package notifications

import (
	"context"
	"crypto/tls"
	"fmt"
	"log"
	"net"
	"net/mail"
	"net/smtp"
	"net/url"
	"strings"
	"time"
)

// SMTPConfig configura el adaptador de correo saliente para verificación de identidad.
type SMTPConfig struct {
	Host        string
	Port        string
	Username    string
	Password    string
	FromAddress string
	FromName    string
	AppDomain   string
}

// SMTPMailer despacha códigos OTP de 6 dígitos por SMTP (STARTTLS/TLS) o en modo asistido si no hay servidor configurado.
type SMTPMailer struct {
	cfg SMTPConfig
}

func NewSMTPMailer(cfg SMTPConfig) *SMTPMailer {
	cfg.Host = strings.TrimSpace(cfg.Host)
	cfg.Port = strings.TrimSpace(cfg.Port)
	if cfg.Port == "" {
		cfg.Port = "587"
	}
	cfg.Username = strings.TrimSpace(cfg.Username)
	cfg.Password = strings.TrimSpace(cfg.Password)
	if strings.Contains(strings.ToLower(cfg.Host), "gmail.com") {
		cfg.Password = strings.ReplaceAll(cfg.Password, " ", "")
	}
	cfg.FromName = strings.TrimSpace(cfg.FromName)
	if cfg.FromName == "" {
		cfg.FromName = "LiveBid Oficial"
	}
	cfg.FromAddress = strings.TrimSpace(cfg.FromAddress)
	if parsed, err := mail.ParseAddress(cfg.FromAddress); err == nil && parsed != nil {
		cfg.FromAddress = strings.TrimSpace(parsed.Address)
		if strings.TrimSpace(parsed.Name) != "" {
			cfg.FromName = strings.TrimSpace(parsed.Name)
		}
	}
	if cfg.FromAddress == "" {
		if cfg.Username != "" && strings.Contains(cfg.Username, "@") {
			cfg.FromAddress = cfg.Username
		} else {
			cfg.FromAddress = "no-reply@subastaslive.me"
		}
	}
	cfg.AppDomain = strings.TrimSpace(cfg.AppDomain)
	if cfg.AppDomain == "" {
		cfg.AppDomain = "subastaslive.me"
	}
	return &SMTPMailer{cfg: cfg}
}

func isPlaceholderValue(v string) bool {
	low := strings.ToLower(strings.TrimSpace(v))
	return low == "" ||
		low == "tucorreo@gmail.com" ||
		low == "abcdefghijklmnop" ||
		strings.Contains(low, "replace-with") ||
		strings.Contains(low, "<apppassword")
}

func (m *SMTPMailer) IsConfigured() bool {
	if m == nil || isPlaceholderValue(m.cfg.Host) {
		return false
	}
	if strings.Contains(strings.ToLower(m.cfg.Host), "gmail.com") &&
		(isPlaceholderValue(m.cfg.Username) || isPlaceholderValue(m.cfg.Password)) {
		return false
	}
	return true
}

func (m *SMTPMailer) ProviderSummary() string {
	if !m.IsConfigured() {
		return "SANDBOX_ASISTIDO"
	}
	return fmt.Sprintf("SMTP (%s:%s)", m.cfg.Host, m.cfg.Port)
}

func (m *SMTPMailer) AppBaseURL() string {
	dom := strings.TrimSpace(m.cfg.AppDomain)
	if dom == "" {
		dom = "subastaslive.me"
	}
	if strings.HasPrefix(dom, "http://") || strings.HasPrefix(dom, "https://") {
		return strings.TrimRight(dom, "/")
	}
	if strings.HasPrefix(dom, "localhost") || strings.HasPrefix(dom, "127.0.0.1") {
		return "http://" + strings.TrimRight(dom, "/")
	}
	return "https://" + strings.TrimRight(dom, "/")
}

func (m *SMTPMailer) SendVerificationCode(ctx context.Context, toEmail, toName, code string) (string, error) {
	if !m.IsConfigured() {
		log.Printf("[AUTH-EMAIL-SANDBOX] Destinatario=%s CódigoOTP=%s (configura SMTP_HOST para despacho real)", toEmail, code)
		return "SANDBOX_ASISTIDO", nil
	}

	subject := fmt.Sprintf("Confirma tu cuenta en LiveBid (%s)", code)
	safeName := strings.TrimSpace(toName)
	if safeName == "" {
		safeName = "Participante"
	}
	confirmLink := fmt.Sprintf("%s/?verify_email=%s&code=%s", m.AppBaseURL(), url.QueryEscape(strings.TrimSpace(toEmail)), url.QueryEscape(code))

	bodyText := fmt.Sprintf(
		"Hola %s,\r\n\r\nBienvenido a LiveBid.\r\n\r\n1) Confirma tu cuenta e ingresa directamente con un clic aquí:\r\n%s\r\n\r\n2) O escribe este código de 6 dígitos en la ventana de registro: %s\r\n\r\nEste enlace y código vencen en 15 minutos y solo se solicitan en tu primer registro.\r\nSi no creaste esta cuenta, puedes ignorar este mensaje.\r\n\r\n@%s #%s\r\n",
		safeName, confirmLink, code, m.cfg.AppDomain, code,
	)
	return m.dispatchPlainMail(ctx, toEmail, subject, bodyText)
}

func (m *SMTPMailer) SendPasswordResetLink(ctx context.Context, toEmail, toName, resetLink string) (string, error) {
	if !m.IsConfigured() {
		log.Printf("[AUTH-RESET-SANDBOX] Destinatario=%s EnlaceRecuperacion=%s", toEmail, resetLink)
		return "SANDBOX_ASISTIDO", nil
	}
	safeName := strings.TrimSpace(toName)
	if safeName == "" {
		safeName = "Participante"
	}
	subject := "Restablece tu contraseña en LiveBid"
	bodyText := fmt.Sprintf(
		"Hola %s,\r\n\r\nRecibimos una solicitud para cambiar la contraseña de tu cuenta en LiveBid.\r\n\r\nHaz clic en el siguiente enlace seguro de un solo uso para crear tu nueva contraseña (válido por 30 minutos):\r\n%s\r\n\r\nSi no solicitaste cambiar tu contraseña, ignora este correo y tu clave actual seguirá protegida.\r\n",
		safeName, resetLink,
	)
	return m.dispatchPlainMail(ctx, toEmail, subject, bodyText)
}

func (m *SMTPMailer) SendTwoFactorCode(ctx context.Context, toEmail, toName, code string) (string, error) {
	if !m.IsConfigured() {
		log.Printf("[AUTH-2FA-SANDBOX] Destinatario=%s Código2FA=%s", toEmail, code)
		return "SANDBOX_ASISTIDO", nil
	}
	safeName := strings.TrimSpace(toName)
	if safeName == "" {
		safeName = "Participante"
	}
	subject := fmt.Sprintf("Código de seguridad 2FA LiveBid: %s", code)
	bodyText := fmt.Sprintf(
		"Hola %s,\r\n\r\nTu código de verificación en dos pasos (2FA) para LiveBid es: %s\r\nVálido por 10 minutos.\r\n\r\nSi no intentaste iniciar sesión, cambia tu contraseña inmediatamente.\r\n\r\n@%s #%s\r\n",
		safeName, code, m.cfg.AppDomain, code,
	)
	return m.dispatchPlainMail(ctx, toEmail, subject, bodyText)
}

func (m *SMTPMailer) dispatchPlainMail(ctx context.Context, toEmail, subject, bodyText string) (string, error) {

	msg := strings.Join([]string{
		fmt.Sprintf("From: %s <%s>", m.cfg.FromName, m.cfg.FromAddress),
		fmt.Sprintf("To: <%s>", toEmail),
		fmt.Sprintf("Subject: %s", subject),
		"MIME-Version: 1.0",
		"Content-Type: text/plain; charset=UTF-8",
		"",
		bodyText,
	}, "\r\n")

	addr := net.JoinHostPort(m.cfg.Host, m.cfg.Port)
	deadline := 8 * time.Second
	if dl, ok := ctx.Deadline(); ok {
		if rem := time.Until(dl); rem > 0 && rem < deadline {
			deadline = rem
		}
	}

	dialer := &net.Dialer{Timeout: deadline}
	var conn net.Conn
	var err error
	if m.cfg.Port == "465" {
		tlsDialer := &tls.Dialer{
			NetDialer: dialer,
			Config:    &tls.Config{ServerName: m.cfg.Host, MinVersion: tls.VersionTLS12},
		}
		conn, err = tlsDialer.DialContext(ctx, "tcp", addr)
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return "", fmt.Errorf("connect smtp %s: %w", addr, err)
	}
	_ = conn.SetDeadline(time.Now().Add(deadline))

	client, err := smtp.NewClient(conn, m.cfg.Host)
	if err != nil {
		_ = conn.Close()
		return "", fmt.Errorf("smtp client init: %w", err)
	}
	defer func() { _ = client.Close() }()

	if m.cfg.Port != "465" {
		if ok, _ := client.Extension("STARTTLS"); ok {
			tlsCfg := &tls.Config{ServerName: m.cfg.Host, MinVersion: tls.VersionTLS12}
			if err := client.StartTLS(tlsCfg); err != nil {
				return "", fmt.Errorf("smtp starttls: %w", err)
			}
		}
	}

	if m.cfg.Username != "" && m.cfg.Password != "" {
		auth := smtp.PlainAuth("", m.cfg.Username, m.cfg.Password, m.cfg.Host)
		if err := client.Auth(auth); err != nil {
			return "", fmt.Errorf("smtp auth: %w", err)
		}
	}

	if err := client.Mail(m.cfg.FromAddress); err != nil {
		return "", fmt.Errorf("smtp mail from: %w", err)
	}
	if err := client.Rcpt(toEmail); err != nil {
		return "", fmt.Errorf("smtp rcpt to: %w", err)
	}
	wc, err := client.Data()
	if err != nil {
		return "", fmt.Errorf("smtp data: %w", err)
	}
	if _, err := wc.Write([]byte(msg)); err != nil {
		_ = wc.Close()
		return "", fmt.Errorf("smtp write: %w", err)
	}
	if err := wc.Close(); err != nil {
		return "", fmt.Errorf("smtp close data: %w", err)
	}
	_ = client.Quit()
	return "SMTP", nil
}
