package notify

import (
	"os"
	"strings"
	"testing"
)

func renderer(t *testing.T, locales ...string) (*Renderer, error) {
	t.Helper()
	return NewRenderer(RendererConfig{FS: os.DirFS("testdata"), Locales: locales})
}

func TestRenderLocalesAndLinks(t *testing.T) {
	r, err := renderer(t, "cs", "en")
	if err != nil {
		t.Fatal(err)
	}
	link := "http://localhost:5173/auth/magic?token=abc_DEF-123"
	cs, err := r.Render(Email, "a@b.cz", "cs", "magic_link", map[string]any{"Link": link})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(cs.Subject, "Přihlášení") || !strings.Contains(cs.HTML, `<a href="`+link) {
		t.Fatalf("cs render: %+v", cs)
	}
	en, _ := r.Render(Email, "a@b.cz", "en", "magic_link", map[string]any{"Link": link})
	if !strings.HasPrefix(en.Subject, "Sign in") {
		t.Fatalf("en subject %q", en.Subject)
	}
	de, _ := r.Render(SMS, "+420", "de", "magic_link", map[string]any{"Link": link})
	if de.Subject != "Přihlášení" || de.HTML != "" {
		t.Fatalf("fallback/sms: %+v", de)
	}
	if LinkToken(cs.Text) != "abc_DEF-123" {
		t.Fatalf("token %q", LinkToken(cs.Text))
	}
	if LinkToken("Open megajob://shift/s-42 now") != "s-42" {
		t.Fatal("app deep link not recognised")
	}
	x, _ := r.Render(Email, "a@b.cz", "en", "invitation", map[string]any{"OrgName": "<b>Evil</b>", "InviterName": "A", "Link": link})
	if strings.Contains(x.HTML, "<b>Evil</b>") {
		t.Fatal("html not escaped")
	}
}

func TestRendererRequiresKeysInAllLocales(t *testing.T) {
	if _, err := renderer(t, "cs", "uk"); err == nil || !strings.Contains(err.Error(), "invitation") {
		t.Fatalf("missing key not reported: %v", err)
	}
	if _, err := renderer(t); err == nil {
		t.Fatal("no locales accepted")
	}
}
