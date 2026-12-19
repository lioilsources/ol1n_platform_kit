package notify

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/smtp"
	"net/textproto"
	"strings"
	"time"

	"github.com/google/uuid"
)

// ErrMailTemporary marks an SMTP failure worth another attempt: the relay
// could not be reached, the conversation broke or the relay answered 4xx.
// When Send runs out of attempts, the error it returns still carries the mark.
var ErrMailTemporary = errors.New("temporary mail failure")

// Defaults of SMTP.
const (
	smtpTimeout = 15 * time.Second
	smtpBackoff = 500 * time.Millisecond
)

// SMTP sends e-mail through an SMTP relay (Mailpit in dev, a transactional
// provider in production).
//
// The zero configuration talks like net/smtp.SendMail: it upgrades to
// STARTTLS when the relay offers it and stays in clear text when it does
// not. A production relay needs RequireTLS (port 587) or ImplicitTLS (port
// 465), otherwise an attacker on the path can strip the encryption.
//
// A delivery failure is returned to the caller with the recipient masked.
type SMTP struct {
	Addr string // host:port
	From string
	Auth smtp.Auth
	// IDDomain is the right-hand side of Message-ID; empty means "localhost".
	// Use the sending domain: spam filters distrust other values.
	IDDomain string
	// RequireTLS fails the delivery when the relay does not offer STARTTLS.
	RequireTLS bool
	// ImplicitTLS opens the connection with TLS (SMTPS, port 465).
	ImplicitTLS bool
	// TLSConfig is optional; ServerName defaults to the host of Addr.
	TLSConfig *tls.Config
	// Timeout bounds one attempt, from dialing to the relay's answer; zero
	// means 15 s.
	Timeout time.Duration
	// Attempts is the total number of tries per message; zero means 1 (the
	// caller's job queue retries). Only failures marked ErrMailTemporary are
	// tried again.
	Attempts int
	// Backoff is the pause before the second attempt, doubled before each
	// further one; zero means 500 ms.
	Backoff time.Duration

	sleep func(ctx context.Context, d time.Duration) error // tests; nil means a timer
}

// Send implements Sender.
func (s *SMTP) Send(ctx context.Context, m Message) error {
	from := s.From
	if i := strings.LastIndex(from, "<"); i >= 0 {
		from = strings.Trim(from[i:], "<>")
	}
	msg := s.build(m)
	attempts, wait := s.Attempts, s.Backoff
	if attempts <= 0 {
		attempts = 1
	}
	if wait <= 0 {
		wait = smtpBackoff
	}
	for i := 1; ; i++ {
		err := s.deliver(ctx, from, m.To, msg)
		if err == nil {
			return nil
		}
		retry := i < attempts && errors.Is(err, ErrMailTemporary) && ctx.Err() == nil
		if !retry || s.pause(ctx, wait) != nil {
			return fmt.Errorf("smtp to %s: %w", MaskEmail(m.To), err)
		}
		wait *= 2
	}
}

// build renders the message: text/plain and, when present, text/html.
func (s *SMTP) build(m Message) []byte {
	boundary := "kit-" + uuid.NewString()
	var b strings.Builder
	h := func(k, v string) { b.WriteString(k + ": " + v + "\r\n") }
	h("From", s.From)
	h("To", m.To)
	h("Subject", mime.QEncoding.Encode("utf-8", m.Subject))
	h("Date", time.Now().Format(time.RFC1123Z))
	h("Message-ID", "<"+uuid.NewString()+"@"+orLocalhost(s.IDDomain)+">")
	h("MIME-Version", "1.0")
	h("Content-Type", `multipart/alternative; boundary="`+boundary+`"`)
	b.WriteString("\r\n")
	part := func(ct, body string) {
		b.WriteString("--" + boundary + "\r\nContent-Type: " + ct + "; charset=utf-8\r\nContent-Transfer-Encoding: 8bit\r\n\r\n")
		b.WriteString(strings.ReplaceAll(body, "\n", "\r\n") + "\r\n")
	}
	part("text/plain", m.Text)
	if m.HTML != "" {
		part("text/html", m.HTML)
	}
	b.WriteString("--" + boundary + "--\r\n")
	return []byte(b.String())
}

// deliver runs one SMTP conversation.
func (s *SMTP) deliver(ctx context.Context, from, to string, msg []byte) error {
	timeout := s.Timeout
	if timeout <= 0 {
		timeout = smtpTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	host, _, err := net.SplitHostPort(s.Addr)
	if err != nil {
		return fmt.Errorf("smtp address: %w", err)
	}
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", s.Addr)
	if err != nil {
		return classifyMail(err, to)
	}
	defer conn.Close()
	// The conversation has no context of its own: end it with the deadline
	// and when the caller gives up.
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()

	cfg := &tls.Config{}
	if s.TLSConfig != nil {
		cfg = s.TLSConfig.Clone()
	}
	if cfg.ServerName == "" {
		cfg.ServerName = host
	}
	if s.ImplicitTLS {
		conn = tls.Client(conn, cfg)
	}
	c, err := smtp.NewClient(conn, host)
	if err != nil {
		return classifyMail(err, to)
	}
	defer c.Close()
	if !s.ImplicitTLS {
		if ok, _ := c.Extension("STARTTLS"); ok {
			if err := c.StartTLS(cfg); err != nil {
				return classifyMail(err, to)
			}
		} else if s.RequireTLS {
			return errors.New("relay does not offer STARTTLS")
		}
	}
	if s.Auth != nil {
		if ok, _ := c.Extension("AUTH"); !ok {
			return errors.New("relay does not support AUTH")
		}
		if err := c.Auth(s.Auth); err != nil {
			return classifyMail(err, to)
		}
	}
	if err := c.Mail(from); err != nil {
		return classifyMail(err, to)
	}
	if err := c.Rcpt(to); err != nil {
		return classifyMail(err, to)
	}
	w, err := c.Data()
	if err != nil {
		return classifyMail(err, to)
	}
	if _, err := w.Write(msg); err != nil {
		return classifyMail(err, to)
	}
	if err := w.Close(); err != nil {
		return classifyMail(err, to)
	}
	// The relay accepted the message; a failed QUIT changes nothing.
	_ = c.Quit()
	return nil
}

// classifyMail marks temporary failures and keeps the recipient, which
// relays like to echo, out of the error text.
func classifyMail(err error, to string) error {
	var pe *textproto.Error
	if errors.As(err, &pe) {
		clean := &textproto.Error{Code: pe.Code, Msg: strings.ReplaceAll(pe.Msg, to, MaskEmail(to))}
		if pe.Code >= 400 && pe.Code < 500 {
			return fmt.Errorf("%w: %w", ErrMailTemporary, clean)
		}
		return clean
	}
	var ne net.Error
	if errors.As(err, &ne) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, net.ErrClosed) || errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("%w: %w", ErrMailTemporary, err)
	}
	return err
}

// pause waits between attempts unless the context ends first.
func (s *SMTP) pause(ctx context.Context, d time.Duration) error {
	if s.sleep != nil {
		return s.sleep(ctx, d)
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
