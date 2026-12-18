package notify

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

var _ Sender = (*SMSGateway)(nil)

const (
	smsTo     = "+420777000001"
	smsText   = "Kód 246810 platí 10 minut."
	smsSecret = "s3cr3t-api-key"
)

// fakeProvider is an adapter for fakeGateway. It puts the key, the number
// and the text into the query string, like the HTTP GET gateways do: the
// worst case for leaks into errors and logs.
type fakeProvider struct{ url string }

func (fakeProvider) Name() string { return "fake" }

func (p fakeProvider) Request(m TextMessage) (*http.Request, error) {
	q := url.Values{"key": {smsSecret}, "to": {m.To}, "text": {m.Text}, "id": {m.ID}}
	return http.NewRequest(http.MethodGet, p.url+"/send?"+q.Encode(), nil)
}

func (fakeProvider) Check(status int, body []byte) error {
	switch {
	case status == http.StatusOK && string(body) == "OK":
		return nil
	case status == http.StatusTooManyRequests || status >= 500:
		return fmt.Errorf("status %d: %w", status, ErrSMSTemporary)
	}
	return fmt.Errorf("status %d", status)
}

type smsHit struct{ key, to, text, id string }

// fakeGateway is the provider's HTTP API. It answers with the scripted
// statuses in turn and with 200 OK after them; status 0 hangs until the
// client gives up.
type fakeGateway struct {
	*httptest.Server
	mu     sync.Mutex
	script []int
	hits   []smsHit
}

func newFakeGateway(t *testing.T, script ...int) *fakeGateway {
	t.Helper()
	g := &fakeGateway{script: script}
	release := make(chan struct{})
	g.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		g.mu.Lock()
		g.hits = append(g.hits, smsHit{q.Get("key"), q.Get("to"), q.Get("text"), q.Get("id")})
		status := http.StatusOK
		if len(g.script) > 0 {
			status, g.script = g.script[0], g.script[1:]
		}
		g.mu.Unlock()
		switch status {
		case 0:
			select {
			case <-r.Context().Done():
			case <-release:
			}
		case http.StatusOK:
			fmt.Fprint(w, "OK")
		default:
			// Echo the request like real gateways do: nothing of it may reach the log.
			http.Error(w, "rejected "+r.URL.RawQuery, status)
		}
	}))
	t.Cleanup(func() { close(release); g.Close() })
	return g
}

func (g *fakeGateway) seen() []smsHit {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]smsHit(nil), g.hits...)
}

// lockedBuffer is a log sink safe for concurrent senders.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// testGateway builds a sender for the fake provider that records its pauses
// instead of sleeping.
func testGateway(g *fakeGateway) (*SMSGateway, *lockedBuffer, *[]time.Duration) {
	logs, pauses := &lockedBuffer{}, &[]time.Duration{}
	s := &SMSGateway{Provider: fakeProvider{url: g.URL}, HTTP: g.Client(), Log: slog.New(slog.NewTextHandler(logs, nil))}
	s.sleep = func(_ context.Context, d time.Duration) error {
		*pauses = append(*pauses, d)
		return nil
	}
	return s, logs, pauses
}

func sms(to string) Message {
	return Message{Channel: SMS, To: to, Template: "login_code", Subject: "Kód", Text: smsText}
}

// assertNoLeak fails when s carries the number, the text or the API key.
func assertNoLeak(t *testing.T, what, s string) {
	t.Helper()
	for _, secret := range []string{smsTo, strings.TrimPrefix(smsTo, "+"), "777000001", smsText, "246810",
		url.QueryEscape(smsText), smsSecret} {
		if strings.Contains(s, secret) {
			t.Errorf("%s leaks %q: %s", what, secret, s)
		}
	}
}

func TestSMSGatewayDeliversBehindSender(t *testing.T) {
	g := newFakeGateway(t)
	s, logs, pauses := testGateway(g)
	var sender Sender = Router{Email: Log{L: slog.Default()}, SMS: s}
	if err := sender.Send(context.Background(), sms(smsTo)); err != nil {
		t.Fatal(err)
	}
	hits := g.seen()
	if len(hits) != 1 || hits[0].to != smsTo || hits[0].text != smsText || hits[0].key != smsSecret || hits[0].id == "" {
		t.Fatalf("gateway got %+v", hits)
	}
	if len(*pauses) != 0 {
		t.Fatalf("paused %v without a failure", *pauses)
	}
	out := logs.String()
	if !strings.Contains(out, "sms sent") || !strings.Contains(out, "+420*******01") || !strings.Contains(out, "template=login_code") {
		t.Fatalf("log: %s", out)
	}
	assertNoLeak(t, "log", out)
}

func TestSMSGatewayRejectsNumbersOutsideE164(t *testing.T) {
	g := newFakeGateway(t)
	s, logs, _ := testGateway(g)
	s.PerMinute = 1
	for _, to := range []string{"", "777000001", "420777000001", "00420777000001", "+420 777 000 001", "+420-777-000-001",
		"+0777000001", "+12345", "+1234567890123456", "+420777O00001", "a@b.cz"} {
		err := s.Send(context.Background(), sms(to))
		if !errors.Is(err, ErrSMSNumber) {
			t.Errorf("%q: err = %v", to, err)
		}
		if err != nil && len(to) > 4 && strings.Contains(err.Error(), to) {
			t.Errorf("%q: error quotes the recipient: %v", to, err)
		}
	}
	if err := s.Send(context.Background(), Message{Channel: SMS, To: smsTo, Text: " \n"}); err == nil {
		t.Error("empty text accepted")
	}
	if n := len(g.seen()); n != 0 {
		t.Fatalf("%d requests for invalid messages", n)
	}
	// The refused messages did not use up the limit of one per minute.
	if err := s.Send(context.Background(), sms(smsTo)); err != nil {
		t.Fatalf("valid number after refused ones: %v", err)
	}
	s.PerMinute = -1 // no limit
	for _, to := range []string{"+12025550123", "+6831234", "+881234567890123"} {
		if err := s.Send(context.Background(), sms(to)); err != nil {
			t.Errorf("%q: %v", to, err)
		}
	}
	if n := len(g.seen()); n != 4 {
		t.Fatalf("gateway got %d messages, want 4", n)
	}
	if strings.Contains(logs.String(), "+12025550123") {
		t.Fatalf("log has a full number: %s", logs.String())
	}
}

func TestSMSGatewayRequestErrorIsFinalAndHidesURL(t *testing.T) {
	g := newFakeGateway(t)
	s, logs, pauses := testGateway(g)
	s.Provider = fakeProvider{url: "http://bad host"}
	err := s.Send(context.Background(), sms(smsTo))
	if err == nil || errors.Is(err, ErrSMSTemporary) || !strings.Contains(err.Error(), "build request") {
		t.Fatalf("err = %v", err)
	}
	if len(g.seen()) != 0 || len(*pauses) != 0 {
		t.Fatalf("retried a request that cannot be built: pauses %v", *pauses)
	}
	assertNoLeak(t, "error", err.Error())
	assertNoLeak(t, "log", logs.String())
}

func TestSMSGatewayRetriesTemporaryFailures(t *testing.T) {
	g := newFakeGateway(t, http.StatusServiceUnavailable, http.StatusTooManyRequests)
	s, logs, pauses := testGateway(g)
	s.Backoff = 200 * time.Millisecond
	if err := s.Send(context.Background(), sms(smsTo)); err != nil {
		t.Fatal(err)
	}
	hits := g.seen()
	if len(hits) != 3 {
		t.Fatalf("%d attempts, want 3", len(hits))
	}
	if hits[0].id != hits[1].id || hits[1].id != hits[2].id {
		t.Fatalf("message id changed between attempts: %+v", hits)
	}
	if got := fmt.Sprint(*pauses); got != "[200ms 400ms]" {
		t.Fatalf("pauses = %s", got)
	}
	out := logs.String()
	if strings.Count(out, "sms attempt failed") != 2 || !strings.Contains(out, "attempt=3") {
		t.Fatalf("log: %s", out)
	}
	assertNoLeak(t, "log", out)
}

func TestSMSGatewayReturnsTheFailureAfterLastAttempt(t *testing.T) {
	g := newFakeGateway(t, 500, 500, 500, 500, 500)
	s, logs, pauses := testGateway(g)
	s.Attempts = 4
	err := s.Send(context.Background(), sms(smsTo))
	if !errors.Is(err, ErrSMSTemporary) {
		t.Fatalf("err = %v", err)
	}
	if n := len(g.seen()); n != 4 {
		t.Fatalf("%d attempts, want 4", n)
	}
	if got := fmt.Sprint(*pauses); got != "[500ms 1s 2s]" {
		t.Fatalf("pauses = %s", got)
	}
	if !strings.Contains(err.Error(), "sms via fake to +420*******01: status 500") {
		t.Fatalf("err = %v", err)
	}
	assertNoLeak(t, "error", err.Error())
	assertNoLeak(t, "log", logs.String())
}

func TestSMSGatewayDoesNotRetryFinalFailure(t *testing.T) {
	g := newFakeGateway(t, http.StatusForbidden)
	s, logs, pauses := testGateway(g)
	err := s.Send(context.Background(), sms(smsTo))
	if err == nil || errors.Is(err, ErrSMSTemporary) || !strings.Contains(err.Error(), "status 403") {
		t.Fatalf("err = %v", err)
	}
	if n := len(g.seen()); n != 1 || len(*pauses) != 0 {
		t.Fatalf("%d attempts, pauses %v", n, *pauses)
	}
	if !strings.Contains(logs.String(), "retry=false") {
		t.Fatalf("log: %s", logs.String())
	}
	assertNoLeak(t, "error", err.Error())
	assertNoLeak(t, "log", logs.String())
}

func TestSMSGatewayTimesOutEachAttempt(t *testing.T) {
	g := newFakeGateway(t, 0, 0)
	s, logs, _ := testGateway(g)
	s.Timeout, s.Attempts = 50*time.Millisecond, 2
	start := time.Now()
	err := s.Send(context.Background(), sms(smsTo))
	if !errors.Is(err, ErrSMSTemporary) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("two 50 ms attempts took %s", d)
	}
	if n := len(g.seen()); n != 2 {
		t.Fatalf("%d attempts, want 2", n)
	}
	assertNoLeak(t, "error", err.Error())
	assertNoLeak(t, "log", logs.String())
}

func TestSMSGatewayStopsWhenCallerGivesUp(t *testing.T) {
	g := newFakeGateway(t, 500, 500)
	s, _, _ := testGateway(g)
	ctx, cancel := context.WithCancel(context.Background())
	s.sleep = func(ctx context.Context, _ time.Duration) error {
		cancel()
		return ctx.Err()
	}
	err := s.Send(ctx, sms(smsTo))
	if err == nil || !strings.Contains(err.Error(), "status 500") {
		t.Fatalf("err = %v", err)
	}
	if n := len(g.seen()); n != 1 {
		t.Fatalf("%d attempts after cancel, want 1", n)
	}
}

func TestSMSGatewayLimitsMessagesPerMinute(t *testing.T) {
	g := newFakeGateway(t)
	s, _, _ := testGateway(g)
	now := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	s.PerMinute = 2
	send := func() error { return s.Send(context.Background(), sms(smsTo)) }
	for i := range 2 {
		if err := send(); err != nil {
			t.Fatalf("message %d: %v", i+1, err)
		}
		now = now.Add(10 * time.Second)
	}
	err := send()
	if !errors.Is(err, ErrSMSRateLimited) {
		t.Fatalf("third message within a minute: %v", err)
	}
	assertNoLeak(t, "error", err.Error())
	if n := len(g.seen()); n != 2 {
		t.Fatalf("gateway got %d messages, want 2", n)
	}
	// 09:01:00: the message of 09:00:00 left the window, the one of 09:00:10 did not.
	now = now.Add(40 * time.Second)
	if err := send(); err != nil {
		t.Fatalf("after the first message aged out: %v", err)
	}
	if err := send(); !errors.Is(err, ErrSMSRateLimited) {
		t.Fatalf("window is full again: %v", err)
	}
	if n := len(g.seen()); n != 3 {
		t.Fatalf("gateway got %d messages, want 3", n)
	}
}

func TestSMSGatewayLimitHoldsForConcurrentSenders(t *testing.T) {
	g := newFakeGateway(t)
	s, _, _ := testGateway(g)
	s.PerMinute = 5
	var wg sync.WaitGroup
	var mu sync.Mutex
	limited := 0
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := s.Send(context.Background(), sms(smsTo))
			mu.Lock()
			defer mu.Unlock()
			switch {
			case errors.Is(err, ErrSMSRateLimited):
				limited++
			case err != nil:
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if n := len(g.seen()); n != 5 || limited != 15 {
		t.Fatalf("delivered %d, limited %d; want 5 and 15", n, limited)
	}
}

func TestSMSGatewayKeepsURLOutOfTransportErrors(t *testing.T) {
	g := newFakeGateway(t)
	s, logs, _ := testGateway(g)
	g.Close() // nothing listens any more: every attempt fails in the HTTP client
	s.Attempts = 2
	err := s.Send(context.Background(), sms(smsTo))
	if !errors.Is(err, ErrSMSTemporary) {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(err.Error(), "+420*******01") {
		t.Fatalf("err = %v", err)
	}
	assertNoLeak(t, "error", err.Error())
	assertNoLeak(t, "log", logs.String())
	if strings.Count(logs.String(), "sms attempt failed") != 2 {
		t.Fatalf("log: %s", logs.String())
	}
}

func TestSMSGatewayWithoutProviderFails(t *testing.T) {
	if err := (&SMSGateway{}).Send(context.Background(), sms(smsTo)); err == nil {
		t.Fatal("sent without a provider")
	}
}

func TestMaskPhone(t *testing.T) {
	for in, want := range map[string]string{
		"+420777000001": "+420*******01",
		"+12025550123":  "+120******23",
		"420777000001":  "4207******01",
		"+6831234":      "***",
		"":              "***",
		"777 000 001":   "***",
		"a@b.cz":        "***",
	} {
		if got := MaskPhone(in); got != want {
			t.Errorf("MaskPhone(%q) = %q, want %q", in, got, want)
		}
	}
}
