// Package mailer define la interfaz de envio de correo y sus implementaciones:
// SMTP (produccion), Log (solo desarrollo) y Noop (sin correo configurado).
package mailer

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/mail"
	"net/smtp"
	"strings"
	"time"
)

// Message es un correo de texto plano.
type Message struct {
	To      string
	Subject string
	Body    string
}

// Sender envia correos.
type Sender interface {
	Send(ctx context.Context, msg Message) error
}

// ErrDisabled indica que no hay correo configurado.
var ErrDisabled = errors.New("mailer: disabled")

// Config configura New.
type Config struct {
	Driver   string // smtp | log | none | ""
	Env      string // production | development
	Host     string
	Port     int
	Username string
	Password string
	From     string
}

// New elige la implementacion. El driver "log" nunca se activa en produccion
// (devuelve error). Sin driver: log en desarrollo y noop en produccion.
func New(cfg Config) (Sender, error) {
	prod := cfg.Env == "production"
	driver := cfg.Driver
	if driver == "" {
		if prod {
			driver = "none"
		} else {
			driver = "log"
		}
	}
	switch driver {
	case "log":
		if prod {
			return nil, errors.New("MAIL_DRIVER=log no esta permitido en produccion")
		}
		return LogSender{}, nil
	case "none":
		return Noop{}, nil
	case "smtp":
		if cfg.Host == "" || cfg.From == "" {
			return nil, errors.New("MAIL_DRIVER=smtp requiere SMTP_HOST y MAIL_FROM")
		}
		if _, err := mail.ParseAddress(cfg.From); err != nil {
			return nil, fmt.Errorf("MAIL_FROM invalido: %w", err)
		}
		port := cfg.Port
		if port == 0 {
			port = 587
		}
		return &SMTPSender{host: cfg.Host, port: port, user: cfg.Username, pass: cfg.Password, from: cfg.From}, nil
	}
	return nil, fmt.Errorf("MAIL_DRIVER desconocido: %q", driver)
}

// Noop descarta los correos devolviendo ErrDisabled.
type Noop struct{}

func (Noop) Send(context.Context, Message) error { return ErrDisabled }

// LogSender escribe el correo en el log. SOLO DESARROLLO (incluye enlaces con
// tokens); New lo rechaza en produccion.
type LogSender struct{}

func (LogSender) Send(_ context.Context, m Message) error {
	slog.Info("mail_dev", slog.String("to", m.To), slog.String("subject", m.Subject), slog.String("body", m.Body))
	return nil
}

// SMTPSender envia por SMTP con STARTTLS (587) o TLS implicito (465).
type SMTPSender struct {
	host, user, pass, from string
	port                   int
}

func clean(s string) string { return strings.NewReplacer("\r", "", "\n", "").Replace(s) }

func (s *SMTPSender) Send(ctx context.Context, m Message) error {
	to, err := mail.ParseAddress(m.To)
	if err != nil {
		return fmt.Errorf("mailer: destinatario invalido: %w", err)
	}
	addr := net.JoinHostPort(s.host, fmt.Sprint(s.port))
	d := net.Dialer{Timeout: 10 * time.Second}
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return fmt.Errorf("mailer: dial: %w", err)
	}
	_ = conn.SetDeadline(time.Now().Add(30 * time.Second))
	tlsCfg := &tls.Config{ServerName: s.host, MinVersion: tls.VersionTLS12}
	if s.port == 465 {
		conn = tls.Client(conn, tlsCfg)
	}
	c, err := smtp.NewClient(conn, s.host)
	if err != nil {
		_ = conn.Close()
		return fmt.Errorf("mailer: client: %w", err)
	}
	defer c.Close() //nolint:errcheck
	if s.port != 465 {
		if ok, _ := c.Extension("STARTTLS"); !ok {
			return errors.New("mailer: el servidor no ofrece STARTTLS")
		}
		if err := c.StartTLS(tlsCfg); err != nil {
			return fmt.Errorf("mailer: starttls: %w", err)
		}
	}
	if s.user != "" {
		if err := c.Auth(smtp.PlainAuth("", s.user, s.pass, s.host)); err != nil {
			return fmt.Errorf("mailer: auth: %w", err)
		}
	}
	from, _ := mail.ParseAddress(s.from)
	if err := c.Mail(from.Address); err != nil {
		return err
	}
	if err := c.Rcpt(to.Address); err != nil {
		return err
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	msg := "From: " + clean(s.from) + "\r\n" +
		"To: " + clean(to.Address) + "\r\n" +
		"Subject: " + mimeSubject(clean(m.Subject)) + "\r\n" +
		"MIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\nContent-Transfer-Encoding: 8bit\r\n\r\n" +
		strings.ReplaceAll(m.Body, "\n", "\r\n")
	if _, err := w.Write([]byte(msg)); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return c.Quit()
}

func mimeSubject(s string) string {
	return mimeQ(s)
}

func mimeQ(s string) string {
	for _, r := range s {
		if r > 127 {
			return "=?UTF-8?B?" + b64(s) + "?="
		}
	}
	return s
}
