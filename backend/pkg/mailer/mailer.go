package mailer

import (
	"errors"
	"fmt"
	"html"
	"log"
	"net/smtp"
	"strings"

	"vnoj-refresh/pkg/settings"
)

var ErrSMTPNotConfigured = errors.New("smtp not configured")

type Mailer struct {
	store *settings.Store
}

func New(store *settings.Store) *Mailer {
	return &Mailer{store: store}
}

func (m *Mailer) Send(to, subject, htmlBody string) error {
	smtpCfg := m.store.SMTP()
	host := strings.TrimSpace(smtpCfg.Host)
	if host == "" {
		log.Println("WARNING: Email not sent because SMTP is not configured. To:", to, "Subject:", subject)
		return ErrSMTPNotConfigured
	}

	username := strings.TrimSpace(smtpCfg.Username)
	from := username
	if from == "" {
		from = "noreply@" + host
	}

	headers := make(map[string]string)
	headers["From"] = from
	headers["To"] = to
	headers["Subject"] = subject
	headers["MIME-Version"] = "1.0"
	headers["Content-Type"] = "text/html; charset=\"UTF-8\""

	message := ""
	for k, v := range headers {
		message += fmt.Sprintf("%s: %s\r\n", k, v)
	}
	message += "\r\n" + htmlBody

	addr := fmt.Sprintf("%s:%d", host, smtpCfg.Port)
	var auth smtp.Auth
	if username != "" || smtpCfg.Password != "" {
		auth = smtp.PlainAuth("", username, smtpCfg.Password, host)
	}

	return smtp.SendMail(addr, auth, from, []string{to}, []byte(message))
}

// SendTestEmail verifies the live SMTP configuration by sending a test email.
func (m *Mailer) SendTestEmail(to string) error {
	siteCfg := m.store.Site()
	subject := fmt.Sprintf("[%s] Kiểm tra cấu hình SMTP / SMTP test", siteCfg.Name)
	body := fmt.Sprintf(
		"<p>Cấu hình SMTP cho <strong>%s</strong> đang hoạt động bình thường.</p><p>URL hệ thống: %s</p>",
		html.EscapeString(siteCfg.Name),
		html.EscapeString(siteCfg.URL),
	)
	return m.Send(to, subject, body)
}

func (m *Mailer) SendEmailVerification(to, username, token string) error {
	siteCfg := m.store.Site()
	actionURL := fmt.Sprintf("%s/verify-email?token=%s", siteCfg.URL, token)
	subject := fmt.Sprintf("Kích hoạt tài khoản %s / Activate your %s account", siteCfg.Name, siteCfg.Name)

	body, err := renderTemplate("email_verification.html", TemplateData{
		SiteName:  siteCfg.Name,
		SiteURL:   siteCfg.URL,
		Username:  username,
		ActionURL: actionURL,
		Token:     token,
		ExpiresIn: "24 giờ / 24 hours",
	})
	if err != nil {
		return err
	}

	return m.Send(to, subject, body)
}

func (m *Mailer) SendPasswordReset(to, username, token string) error {
	siteCfg := m.store.Site()
	actionURL := fmt.Sprintf("%s/reset-password?token=%s", siteCfg.URL, token)
	subject := fmt.Sprintf("Đặt lại mật khẩu %s / Reset your %s password", siteCfg.Name, siteCfg.Name)

	body, err := renderTemplate("password_reset.html", TemplateData{
		SiteName:  siteCfg.Name,
		SiteURL:   siteCfg.URL,
		Username:  username,
		ActionURL: actionURL,
		Token:     token,
		ExpiresIn: "10 phút / 10 minutes",
	})
	if err != nil {
		return err
	}

	return m.Send(to, subject, body)
}

func (m *Mailer) SendPasswordChanged(to, username string) error {
	siteCfg := m.store.Site()
	subject := fmt.Sprintf("Mật khẩu đã thay đổi / Password changed — %s", siteCfg.Name)

	body, err := renderTemplate("password_changed.html", TemplateData{
		SiteName: siteCfg.Name,
		SiteURL:  siteCfg.URL,
		Username: username,
	})
	if err != nil {
		return err
	}

	return m.Send(to, subject, body)
}
