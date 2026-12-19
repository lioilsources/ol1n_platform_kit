package notify

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"log/slog"
	"math/big"
	"net"
	"net/smtp"
	"strings"
	"sync"
	"testing"
	"time"
)

var _ Sender = (*SMTP)(nil)

const mailTo = "jan.novak@example.test"

// fakeRelay is a minimal SMTP server for one test.
type fakeRelay struct {
	ln       net.Listener
	tlsCfg   *tls.Config // non-nil: STARTTLS is offered (or implicit TLS is spoken)
	implicit bool
	auth     bool
	hang     bool
	release  chan struct{}

	mu       sync.Mutex
	rcpt     []string // scripted answers to RCPT, then "250 ok"
	conns    int
	msgs     []string
	sawTLS   bool
	sawAuth  bool
	mailFrom string
}

// relayTLS makes a certificate for 127.0.0.1 and the client pool that trusts it.
func relayTLS(t *testing.T) (*tls.Config, *tls.Config) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "fake relay"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, IsCA: true, BasicConstraintsValid: true,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	server := &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
	return server, &tls.Config{RootCAs: pool}
}

func startRelay(t *testing.T, r *fakeRelay) *fakeRelay {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	r.ln, r.release = ln, make(chan struct{})
	var wg sync.WaitGroup
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				defer conn.Close()
				r.serve(conn)
			}()
		}
	}()
	t.Cleanup(func() { close(r.release); ln.Close(); wg.Wait() })
	return r
}

func (r *fakeRelay) serve(conn net.Conn) {
	r.mu.Lock()
	r.conns++
	r.mu.Unlock()
	if r.hang {
		<-r.release
		return
	}
	secure := false
	if r.implicit {
		conn, secure = tls.Server(conn, r.tlsCfg), true
	}
	rd := bufio.NewReader(conn)
	say := func(s string) { _, _ = conn.Write([]byte(s + "\r\n")) }
	say("220 fake ESMTP")
	for {
		line, err := rd.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		cmd := strings.ToUpper(line)
		switch {
		case strings.HasPrefix(cmd, "EHLO"):
			say("250-fake greets you") // the first line is the greeting, extensions follow
			if r.tlsCfg != nil && !secure {
				say("250-STARTTLS")
			}
			if r.auth {
				say("250-AUTH PLAIN")
			}
			say("250 SIZE 1000000")
		case cmd == "STARTTLS":
			say("220 go ahead")
			conn, secure = tls.Server(conn, r.tlsCfg), true
			rd = bufio.NewReader(conn)
		case strings.HasPrefix(cmd, "AUTH"):
			r.mu.Lock()
			r.sawAuth = true
			r.mu.Unlock()
			say("235 ok")
		case strings.HasPrefix(cmd, "MAIL FROM:"):
			r.mu.Lock()
			r.mailFrom, r.sawTLS = line[len("MAIL FROM:"):], secure
			r.mu.Unlock()
			say("250 ok")
		case strings.HasPrefix(cmd, "RCPT TO:"):
			r.mu.Lock()
			answer := "250 ok"
			if len(r.rcpt) > 0 {
				answer, r.rcpt = r.rcpt[0], r.rcpt[1:]
			}
			r.mu.Unlock()
			say(answer)
		case cmd == "DATA":
			say("354 send it")
			var b bytes.Buffer
			for {
				l, err := rd.ReadString('\n')
				if err != nil {
					return
				}
				if l == ".\r\n" {
					break
				}
				b.WriteString(l)
			}
			r.mu.Lock()
			r.msgs = append(r.msgs, b.String())
			r.mu.Unlock()
			say("250 queued")
		case cmd == "QUIT":
			say("221 bye")
			return
		default:
			say("500 what")
		}
	}
}

func (r *fakeRelay) state() (conns int, msgs []string, sawTLS, sawAuth bool, from string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.conns, append([]string(nil), r.msgs...), r.sawTLS, r.sawAuth, r.mailFrom
}

func mail() Message {
	return Message{Channel: Email, To: mailTo, Template: "login_code", Subject: "Přihlášení", Text: "Kód 246810.\n.tečka na začátku řádku"}
}

func TestSMTPDeliversPlainTextWithHeaders(t *testing.T) {
	r := startRelay(t, &fakeRelay{})
	s := &SMTP{Addr: r.ln.Addr().String(), From: "MegaJob <noreply@example.test>", IDDomain: "example.test"}
	if err := s.Send(context.Background(), mail()); err != nil {
		t.Fatal(err)
	}
	conns, msgs, sawTLS, _, from := r.state()
	if conns != 1 || len(msgs) != 1 || sawTLS {
		t.Fatalf("conns %d, msgs %d, tls %v", conns, len(msgs), sawTLS)
	}
	if !strings.Contains(from, "<noreply@example.test>") {
		t.Fatalf("envelope sender %q", from)
	}
	m := msgs[0]
	for _, want := range []string{"From: MegaJob <noreply@example.test>\r\n", "To: " + mailTo + "\r\n", "Subject: =?utf-8?q?",
		"@example.test>\r\n", "Message-ID: <", "Date: ", "Content-Type: text/plain; charset=utf-8", "Kód 246810.\r\n", "tečka na začátku"} {
		if !strings.Contains(m, want) {
			t.Errorf("message lacks %q:\n%s", want, m)
		}
	}
	if strings.Contains(m, "text/html") {
		t.Errorf("html part without HTML:\n%s", m)
	}
}

func TestSMTPStartTLSAndLogin(t *testing.T) {
	server, client := relayTLS(t)
	r := startRelay(t, &fakeRelay{tlsCfg: server, auth: true})
	s := &SMTP{Addr: r.ln.Addr().String(), From: "noreply@example.test", RequireTLS: true, TLSConfig: client,
		Auth: smtp.PlainAuth("", "user", "pass", "127.0.0.1")}
	if err := s.Send(context.Background(), mail()); err != nil {
		t.Fatal(err)
	}
	if _, msgs, sawTLS, sawAuth, _ := r.state(); len(msgs) != 1 || !sawTLS || !sawAuth {
		t.Fatalf("msgs %d, tls %v, auth %v", len(msgs), sawTLS, sawAuth)
	}
}

func TestSMTPImplicitTLS(t *testing.T) {
	server, client := relayTLS(t)
	r := startRelay(t, &fakeRelay{tlsCfg: server, implicit: true})
	s := &SMTP{Addr: r.ln.Addr().String(), From: "noreply@example.test", ImplicitTLS: true, TLSConfig: client}
	if err := s.Send(context.Background(), mail()); err != nil {
		t.Fatal(err)
	}
	if _, msgs, sawTLS, _, _ := r.state(); len(msgs) != 1 || !sawTLS {
		t.Fatalf("msgs %d, tls %v", len(msgs), sawTLS)
	}
}

func TestSMTPRequireTLSRefusesClearText(t *testing.T) {
	r := startRelay(t, &fakeRelay{})
	s := &SMTP{Addr: r.ln.Addr().String(), From: "noreply@example.test", RequireTLS: true, Attempts: 3}
	err := s.Send(context.Background(), mail())
	if err == nil || errors.Is(err, ErrMailTemporary) || !strings.Contains(err.Error(), "STARTTLS") {
		t.Fatalf("err = %v", err)
	}
	if conns, msgs, _, _, _ := r.state(); conns != 1 || len(msgs) != 0 {
		t.Fatalf("conns %d, msgs %d", conns, len(msgs))
	}
}

func TestSMTPUntrustedCertificateIsFinal(t *testing.T) {
	server, _ := relayTLS(t)
	r := startRelay(t, &fakeRelay{tlsCfg: server})
	s := &SMTP{Addr: r.ln.Addr().String(), From: "noreply@example.test", Attempts: 3}
	err := s.Send(context.Background(), mail())
	if err == nil || errors.Is(err, ErrMailTemporary) {
		t.Fatalf("err = %v", err)
	}
	if _, msgs, _, _, _ := r.state(); len(msgs) != 0 {
		t.Fatal("delivered over an untrusted connection")
	}
}

func TestSMTPRetriesOnlyTemporaryFailures(t *testing.T) {
	r := startRelay(t, &fakeRelay{rcpt: []string{"451 4.3.0 <" + mailTo + "> try later"}})
	var pauses []time.Duration
	s := &SMTP{Addr: r.ln.Addr().String(), From: "noreply@example.test", Attempts: 3}
	s.sleep = func(_ context.Context, d time.Duration) error { pauses = append(pauses, d); return nil }
	if err := s.Send(context.Background(), mail()); err != nil {
		t.Fatal(err)
	}
	if conns, msgs, _, _, _ := r.state(); conns != 2 || len(msgs) != 1 || len(pauses) != 1 || pauses[0] != 500*time.Millisecond {
		t.Fatalf("conns %d, msgs %d, pauses %v", conns, len(msgs), pauses)
	}

	// Without Attempts the temporary failure goes straight to the caller.
	r = startRelay(t, &fakeRelay{rcpt: []string{"451 4.3.0 try later"}})
	s = &SMTP{Addr: r.ln.Addr().String(), From: "noreply@example.test"}
	if err := s.Send(context.Background(), mail()); !errors.Is(err, ErrMailTemporary) {
		t.Fatalf("err = %v", err)
	}
	if conns, _, _, _, _ := r.state(); conns != 1 {
		t.Fatalf("conns %d, want 1", conns)
	}

	// A 5xx answer is final and the echoed recipient is masked.
	r = startRelay(t, &fakeRelay{rcpt: []string{"550 5.1.1 <" + mailTo + "> unknown user"}})
	s = &SMTP{Addr: r.ln.Addr().String(), From: "noreply@example.test", Attempts: 3}
	err := s.Send(context.Background(), mail())
	if err == nil || errors.Is(err, ErrMailTemporary) || !strings.Contains(err.Error(), "550") {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(err.Error(), mailTo) || !strings.Contains(err.Error(), "j***@example.test") {
		t.Fatalf("recipient not masked: %v", err)
	}
	if conns, msgs, _, _, _ := r.state(); conns != 1 || len(msgs) != 0 {
		t.Fatalf("conns %d, msgs %d", conns, len(msgs))
	}
}

func TestSMTPTimesOut(t *testing.T) {
	r := startRelay(t, &fakeRelay{hang: true})
	s := &SMTP{Addr: r.ln.Addr().String(), From: "noreply@example.test", Timeout: 100 * time.Millisecond, Attempts: 2}
	s.sleep = func(context.Context, time.Duration) error { return nil }
	start := time.Now()
	err := s.Send(context.Background(), mail())
	if !errors.Is(err, ErrMailTemporary) {
		t.Fatalf("err = %v", err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("two 100 ms attempts took %s", d)
	}
	if conns, _, _, _, _ := r.state(); conns != 2 {
		t.Fatalf("conns %d, want 2", conns)
	}
}

func TestSMTPUnreachableRelayIsTemporary(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	s := &SMTP{Addr: addr, From: "noreply@example.test"}
	if err := s.Send(context.Background(), mail()); !errors.Is(err, ErrMailTemporary) {
		t.Fatalf("err = %v", err)
	}
}

func TestLogMasksRecipient(t *testing.T) {
	var buf bytes.Buffer
	l := Log{L: slog.New(slog.NewTextHandler(&buf, nil))}
	_ = l.Send(context.Background(), mail())
	_ = l.Send(context.Background(), Message{Channel: SMS, To: "+420777000001", Template: "login_code", Subject: "Kód", Text: "Kód 246810"})
	out := buf.String()
	for _, leak := range []string{mailTo, "jan.novak", "+420777000001", "246810"} {
		if strings.Contains(out, leak) {
			t.Errorf("log leaks %q: %s", leak, out)
		}
	}
	if !strings.Contains(out, "j***@example.test") || !strings.Contains(out, "+420*******01") {
		t.Fatalf("log: %s", out)
	}
}

func TestMaskEmail(t *testing.T) {
	for in, want := range map[string]string{
		mailTo:                "j***@example.test",
		"a@b.cz":              "a***@b.cz",
		"":                    "***",
		"@b.cz":               "***",
		"a@":                  "***",
		"no-at-sign":          "***",
		"Jan <jan@b.cz>":      "***",
		"+420777000001":       "***",
		"sms+420777@sms.test": "s***@sms.test",
	} {
		if got := MaskEmail(in); got != want {
			t.Errorf("MaskEmail(%q) = %q, want %q", in, got, want)
		}
	}
}
