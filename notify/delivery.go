package notify

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
)

// Sender delivers one message.
type Sender interface {
	Send(ctx context.Context, m Message) error
}

// Log writes messages to the log instead of delivering them. The recipient
// is masked (MaskPhone for SMS, MaskEmail otherwise) and the text is never
// logged.
type Log struct{ L *slog.Logger }

// Send implements Sender.
func (l Log) Send(_ context.Context, m Message) error {
	to := MaskEmail(m.To)
	if m.Channel == SMS {
		to = MaskPhone(m.To)
	}
	l.L.Info("message (not delivered)", "channel", m.Channel, "to", to, "template", m.Template, "subject", m.Subject)
	return nil
}

// MaskEmail hides the local part of an e-mail address for logs and errors:
// "jan.novak@example.com" becomes "j***@example.com". Anything that is not
// an address becomes "***".
func MaskEmail(addr string) string {
	at := strings.LastIndex(addr, "@")
	if at < 1 || at == len(addr)-1 || strings.ContainsAny(addr, " \r\n<>") {
		return "***"
	}
	return addr[:1] + "***" + addr[at:]
}

// SMSViaEmail is the mock SMS provider: each SMS becomes an e-mail to
// sms+<number>@sms.<Domain> so it shows up in Mailpit next to other mail.
type SMSViaEmail struct {
	Email  Sender
	Domain string // empty means "localhost"
}

// Send implements Sender.
func (s SMSViaEmail) Send(ctx context.Context, m Message) error {
	digits := strings.TrimPrefix(m.To, "+")
	return s.Email.Send(ctx, Message{Channel: Email, To: "sms+" + digits + "@sms." + orLocalhost(s.Domain),
		Template: m.Template, Subject: "SMS " + m.To, Text: m.Text})
}

// Router picks the sender by channel.
type Router struct{ Email, SMS Sender }

// Send implements Sender.
func (r Router) Send(ctx context.Context, m Message) error {
	switch m.Channel {
	case Email:
		return r.Email.Send(ctx, m)
	case SMS:
		return r.SMS.Send(ctx, m)
	}
	return fmt.Errorf("unknown channel %q", m.Channel)
}

func orLocalhost(d string) string {
	if d == "" {
		return "localhost"
	}
	return d
}
