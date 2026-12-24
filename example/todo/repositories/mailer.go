package repositories

import (
	"context"
	"fmt"
	"net"
	"net/smtp"

	"github.com/bwees/gusset/example/todo/config"
)

// Mailer is an outside system. It is an interface, so that a test can use a fake.
type Mailer interface {
	Send(ctx context.Context, to, subject, text string) error
}

// MailClient sends messages through a mail server.
type MailClient struct{ config config.Mail }

func NewMailClient(c config.Mail) *MailClient { return &MailClient{config: c} }

func (c *MailClient) Send(_ context.Context, to, subject, text string) error {
	message := fmt.Sprintf("To: %s\r\nSubject: %s\r\n\r\n%s\r\n", to, subject, text)
	var login smtp.Auth
	if c.config.User != "" {
		login = smtp.PlainAuth("", c.config.User, c.config.Password.Reveal(), c.config.Host)
	}
	return smtp.SendMail(net.JoinHostPort(c.config.Host, c.config.Port), login, c.config.From, []string{to}, []byte(message))
}
