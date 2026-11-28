// Package notify renders localized e-mail and SMS messages, delivers them
// through a transactional outbox (a job inserted in the same database
// transaction as the change that triggered it) and sends push notifications
// (FCM, Web Push) to the devices of a user.
package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io/fs"
	"path"
	"regexp"
	"strings"
	"sync"
	"text/template"

	"github.com/jackc/pgx/v5"
)

// Channels.
const (
	Email = "email"
	SMS   = "sms"
)

// Message is a rendered message ready for delivery.
type Message struct {
	Channel  string `json:"channel"`
	To       string `json:"to"`
	Template string `json:"template"`
	Subject  string `json:"subject"`
	Text     string `json:"text"`
	HTML     string `json:"html,omitempty"`
}

// Outbox enqueues messages inside a transaction.
type Outbox interface {
	Enqueue(ctx context.Context, tx pgx.Tx, msg Message) error
}

type tmpl struct{ subject, text *template.Template }

// RendererConfig describes the application's message templates.
type RendererConfig struct {
	// FS holds <Dir>/<locale>.json files: {"key": {"Subject": "...", "Text": "..."}}
	// with text/template bodies.
	FS  fs.FS
	Dir string
	// Locales to load; the first is the fallback for unknown locales and the
	// reference: every one of its keys must exist in all other locales.
	Locales []string
	// TextColor and LinkColor style the HTML part (CSS colors).
	TextColor, LinkColor string
}

// Renderer renders message templates for a locale.
type Renderer struct {
	byLocale  map[string]map[string]tmpl
	fallback  string
	textColor string
	linkColor string
}

// NewRenderer parses the templates of every locale.
func NewRenderer(cfg RendererConfig) (*Renderer, error) {
	if len(cfg.Locales) == 0 {
		return nil, errors.New("notify: no locales")
	}
	r := &Renderer{byLocale: map[string]map[string]tmpl{}, fallback: cfg.Locales[0],
		textColor: cfg.TextColor, linkColor: cfg.LinkColor}
	if r.textColor == "" {
		r.textColor = "#1c1917"
	}
	if r.linkColor == "" {
		r.linkColor = "#0f766e"
	}
	for _, loc := range cfg.Locales {
		name := path.Join(cfg.Dir, loc+".json")
		raw, err := fs.ReadFile(cfg.FS, name)
		if err != nil {
			return nil, err
		}
		var defs map[string]struct{ Subject, Text string }
		if err := json.Unmarshal(raw, &defs); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		r.byLocale[loc] = map[string]tmpl{}
		for key, d := range defs {
			s, err := template.New(key).Parse(d.Subject)
			if err != nil {
				return nil, err
			}
			t, err := template.New(key).Parse(d.Text)
			if err != nil {
				return nil, err
			}
			r.byLocale[loc][key] = tmpl{s, t}
		}
	}
	for _, loc := range cfg.Locales[1:] {
		for key := range r.byLocale[r.fallback] {
			if _, ok := r.byLocale[loc][key]; !ok {
				return nil, fmt.Errorf("message %q missing in %s", key, loc)
			}
		}
	}
	return r, nil
}

// Render builds a message for channel/to from template key.
func (r *Renderer) Render(channel, to, locale, key string, data any) (Message, error) {
	set, ok := r.byLocale[locale]
	if !ok {
		set = r.byLocale[r.fallback]
	}
	t, ok := set[key]
	if !ok {
		return Message{}, fmt.Errorf("unknown message %q", key)
	}
	var subj, body bytes.Buffer
	if err := t.subject.Execute(&subj, data); err != nil {
		return Message{}, err
	}
	if err := t.text.Execute(&body, data); err != nil {
		return Message{}, err
	}
	m := Message{Channel: channel, To: to, Template: key, Subject: subj.String(), Text: body.String()}
	if channel == Email {
		m.HTML = r.toHTML(m.Text)
	}
	return m, nil
}

// urlRe matches web links and app deep links (scheme://...).
var urlRe = regexp.MustCompile(`\b(?:https?|[a-z][a-z0-9+.-]*)://[^\s]+`)

// toHTML turns the plain text body into minimal, escaped HTML with links.
func (r *Renderer) toHTML(text string) string {
	var b strings.Builder
	b.WriteString(`<!doctype html><html><body style="font-family:system-ui,sans-serif;line-height:1.5;color:` + r.textColor + `">`)
	for _, para := range strings.Split(text, "\n\n") {
		esc := html.EscapeString(para)
		esc = urlRe.ReplaceAllStringFunc(esc, func(u string) string {
			return `<a href="` + u + `" style="color:` + r.linkColor + `">` + u + `</a>`
		})
		b.WriteString("<p>" + strings.ReplaceAll(esc, "\n", "<br>") + "</p>")
	}
	b.WriteString("</body></html>")
	return b.String()
}

// MemoryOutbox collects messages in memory (tests).
type MemoryOutbox struct {
	mu   sync.Mutex
	msgs []Message
}

// Enqueue implements Outbox.
func (o *MemoryOutbox) Enqueue(_ context.Context, _ pgx.Tx, m Message) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.msgs = append(o.msgs, m)
	return nil
}

// Last returns the newest message to a recipient with the template key.
func (o *MemoryOutbox) Last(to, key string) (Message, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	for i := len(o.msgs) - 1; i >= 0; i-- {
		if strings.EqualFold(o.msgs[i].To, to) && o.msgs[i].Template == key {
			return o.msgs[i], true
		}
	}
	return Message{}, false
}

// All returns all messages to a recipient with the template key.
func (o *MemoryOutbox) All(to, key string) []Message {
	o.mu.Lock()
	defer o.mu.Unlock()
	var out []Message
	for _, m := range o.msgs {
		if strings.EqualFold(m.To, to) && m.Template == key {
			out = append(out, m)
		}
	}
	return out
}

// LinkToken extracts the token query parameter from the first link in text.
func LinkToken(text string) string {
	u := urlRe.FindString(text)
	if i := strings.Index(u, "token="); i >= 0 {
		t := u[i+len("token="):]
		if j := strings.IndexAny(t, "&#"); j >= 0 {
			t = t[:j]
		}
		return t
	}
	if i := strings.LastIndex(u, "/"); i >= 0 {
		return u[i+1:]
	}
	return ""
}
