// Package mail отправляет одноразовые коды по SMTP.
package mail

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/smtp"
	"time"

	"github.com/goldendime/it_project/backend/internal/users/model"
)

type SMTP struct{ Config users.Config }

// Send возвращает успех после приёма письма сервером. Без TLS авторизация запрещена.
func (s SMTP) Send(ctx context.Context, to, purpose, code string, minutes int) error {
	cfg := s.Config
	if cfg.SMTPFrom == "" {
		cfg.SMTPFrom = "noreply" + "@mai.demo"
	}

	host, _, err := net.SplitHostPort(cfg.SMTPAddr)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(ctx, 9*time.Second)
	defer cancel()

	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", cfg.SMTPAddr)
	if err != nil {
		return err
	}

	defer func() { _ = conn.Close() }()

	deadline, _ := ctx.Deadline()
	if err = conn.SetDeadline(deadline); err != nil {
		return err
	}

	client, err := smtp.NewClient(conn, host)
	if err != nil {
		return err
	}

	defer func() { _ = client.Close() }()

	hasTLS, _ := client.Extension("STARTTLS")
	if hasTLS {
		if err = client.StartTLS(&tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}); err != nil {
			return err
		}
	} else if cfg.SMTPRequireTLS || cfg.SMTPUser != "" {
		return errors.New("smtp requires STARTTLS")
	}

	if cfg.SMTPUser != "" {
		if err = client.Auth(smtp.PlainAuth("", cfg.SMTPUser, cfg.SMTPPassword, host)); err != nil {
			return err
		}
	}

	if err = client.Mail(cfg.SMTPFrom); err != nil {
		return err
	}
	if err = client.Rcpt(to); err != nil {
		return err
	}

	w, err := client.Data()
	if err != nil {
		return err
	}

	subject := "Registration"
	label := "регистрации"
	if purpose == users.PasswordResetCode {
		subject = "Password reset"
		label = "восстановления пароля"
	}

	_, err = io.WriteString(w, fmt.Sprintf("From: %s\r\nTo: %s\r\nSubject: MAI Points - %s\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\nContent-Transfer-Encoding: 8bit\r\n\r\nКод %s в «Баллы МАИ»: %s. Срок действия — %d мин.\r\n", cfg.SMTPFrom, to, subject, label, code, minutes))
	if err != nil {
		return err
	}

	if err = w.Close(); err != nil {
		return err
	}

	// Сервер уже принял письмо после DATA. Ошибка QUIT не требует повторной отправки.
	_ = client.Quit()
	return nil
}
