package notify

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

// Errors of SMSGateway; callers tell them apart with errors.Is.
var (
	// ErrSMSNumber means the recipient is not an E.164 number. Nothing was
	// sent and a retry cannot help.
	ErrSMSNumber = errors.New("recipient is not an E.164 number")
	// ErrSMSRateLimited means the per-minute limit is used up. Nothing was
	// sent; the caller may try again later.
	ErrSMSRateLimited = errors.New("sms rate limit reached")
	// ErrSMSTemporary marks a failure worth another attempt. SMSProvider.Check
	// wraps it; SMSGateway adds it to transport errors and timeouts. When Send
	// runs out of attempts, the error it returns still carries the mark.
	ErrSMSTemporary = errors.New("temporary sms failure")
)

// TextMessage is one SMS handed to a provider.
type TextMessage struct {
	// ID is unique per message and the same for every attempt, so a provider
	// that supports a client reference can drop the repeat of a message it
	// already accepted.
	ID   string
	To   string // E.164, already validated
	Text string
}

// SMSProvider describes the HTTP API of one SMS gateway. An adapter holds the
// endpoint, the credentials and the sender name; SMSGateway adds validation,
// timeout, retries, the rate limit and logging.
type SMSProvider interface {
	// Name identifies the provider in logs and errors.
	Name() string
	// Request builds the HTTP call that submits m. It runs once per attempt;
	// SMSGateway binds the request to the context and the timeout.
	Request(m TextMessage) (*http.Request, error)
	// Check reads the provider's answer: nil means the message was accepted.
	// An error wrapping ErrSMSTemporary is retried, any other is final. The
	// error reaches the caller's log, so it must not quote the recipient, the
	// text or the credentials (gateways like to echo the request).
	Check(status int, body []byte) error
}

// Defaults of SMSGateway.
const (
	smsTimeout   = 10 * time.Second
	smsAttempts  = 3
	smsBackoff   = 500 * time.Millisecond
	smsPerMinute = 30
)

// SMSGateway sends SMS through the HTTP API of a provider. It implements
// Sender; use it by pointer (it keeps the state of the rate limit).
//
// A delivery failure is returned to the caller, who decides what it means
// (retry the job, fail the request). Logs and errors carry the recipient
// masked and never the text.
//
// A retry after a timeout can repeat a message the provider did accept;
// TextMessage.ID lets the provider prevent that where it can.
type SMSGateway struct {
	Provider SMSProvider
	// HTTP is the client; nil means http.DefaultClient.
	HTTP *http.Client
	// Timeout bounds one attempt; zero means 10 s.
	Timeout time.Duration
	// Attempts is the total number of tries per message; zero means 3.
	Attempts int
	// Backoff is the pause before the second attempt, doubled before each
	// further one; zero means 500 ms.
	Backoff time.Duration
	// PerMinute caps the messages handed to the provider within any 60 s;
	// zero means 30, a negative value means no limit. The count is kept in
	// this process: every replica has its own.
	PerMinute int
	// Log gets a line per delivered message and per failed attempt; nil
	// means slog.Default().
	Log *slog.Logger

	mu   sync.Mutex
	sent []time.Time // messages handed to the provider in the last minute

	now   func() time.Time                                 // tests; nil means time.Now
	sleep func(ctx context.Context, d time.Duration) error // tests; nil means a timer
}

// e164 is "+", a country code that does not start with 0 and 7 to 15 digits in total.
var e164 = regexp.MustCompile(`^\+[1-9][0-9]{6,14}$`)

// Send implements Sender. m.To must be in E.164; normalizing what a user
// typed is the application's job (it knows the default country).
func (g *SMSGateway) Send(ctx context.Context, m Message) error {
	if g.Provider == nil {
		return errors.New("sms: no provider configured")
	}
	name, to := g.Provider.Name(), MaskPhone(m.To)
	fail := func(err error) error { return fmt.Errorf("sms via %s to %s: %w", name, to, err) }
	if !e164.MatchString(m.To) {
		return fail(ErrSMSNumber)
	}
	if strings.TrimSpace(m.Text) == "" {
		return fail(errors.New("empty text"))
	}
	if !g.take() {
		return fail(ErrSMSRateLimited)
	}
	tm := TextMessage{ID: uuid.NewString(), To: m.To, Text: m.Text}
	attempts, wait := g.Attempts, g.Backoff
	if attempts <= 0 {
		attempts = smsAttempts
	}
	if wait <= 0 {
		wait = smsBackoff
	}
	log := logger(g.Log)
	for i := 1; ; i++ {
		err := g.attempt(ctx, tm)
		if err == nil {
			log.Info("sms sent", "provider", name, "to", to, "template", m.Template, "attempt", i)
			return nil
		}
		retry := i < attempts && errors.Is(err, ErrSMSTemporary) && ctx.Err() == nil
		log.Warn("sms attempt failed", "provider", name, "to", to, "template", m.Template, "attempt", i, "retry", retry, "err", err)
		if !retry || g.pause(ctx, wait) != nil {
			return fail(err)
		}
		wait *= 2
	}
}

// attempt makes one HTTP call to the provider.
func (g *SMSGateway) attempt(ctx context.Context, m TextMessage) error {
	timeout := g.Timeout
	if timeout <= 0 {
		timeout = smsTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := g.Provider.Request(m)
	if err != nil {
		return fmt.Errorf("build request: %w", withoutURL(err))
	}
	client := g.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	res, err := client.Do(req.WithContext(ctx))
	if err != nil {
		return fmt.Errorf("%w: %w", ErrSMSTemporary, withoutURL(err))
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	if err != nil {
		return fmt.Errorf("%w: read response: %w", ErrSMSTemporary, withoutURL(err))
	}
	return g.Provider.Check(res.StatusCode, body)
}

// withoutURL drops the request URL from an HTTP client error: gateways that
// take the number, the text and the credentials as query parameters would
// otherwise leak all three into the log.
func withoutURL(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

// take books one message against the per-minute limit.
func (g *SMSGateway) take() bool {
	limit := g.PerMinute
	if limit < 0 {
		return true
	}
	if limit == 0 {
		limit = smsPerMinute
	}
	now := time.Now
	if g.now != nil {
		now = g.now
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	t := now()
	old := 0
	for old < len(g.sent) && !g.sent[old].After(t.Add(-time.Minute)) {
		old++
	}
	g.sent = append(g.sent[:0], g.sent[old:]...)
	if len(g.sent) >= limit {
		return false
	}
	g.sent = append(g.sent, t)
	return true
}

// pause waits between attempts unless the context ends first.
func (g *SMSGateway) pause(ctx context.Context, d time.Duration) error {
	if g.sleep != nil {
		return g.sleep(ctx, d)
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

var phoneLike = regexp.MustCompile(`^\+?[0-9]{10,}$`)

// MaskPhone hides the middle of a phone number for logs and errors:
// "+420777000001" becomes "+420*******01". Anything that does not look like
// a full number becomes "***", so a mistyped recipient is not logged either.
func MaskPhone(phone string) string {
	if !phoneLike.MatchString(phone) {
		return "***"
	}
	const head, tail = 4, 2
	return phone[:head] + strings.Repeat("*", len(phone)-head-tail) + phone[len(phone)-tail:]
}
