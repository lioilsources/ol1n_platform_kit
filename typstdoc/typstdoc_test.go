package typstdoc

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"testing"
)

func TestMissingBinaryAndTemplate(t *testing.T) {
	r := Renderer{FS: os.DirFS("testdata"), Bin: "no-such-typst-binary"}
	if _, err := r.Render(context.Background(), "hello", nil); !errors.Is(err, ErrNoTypst) {
		t.Fatalf("missing binary: %v", err)
	}
	if _, err := exec.LookPath("typst"); err != nil {
		t.Skip("typst not installed")
	}
	r.Bin = ""
	if _, err := r.Render(context.Background(), "nope", nil); !errors.Is(err, ErrUnknownTemplate) {
		t.Fatalf("unknown template: %v", err)
	}
	pdf, err := r.Render(context.Background(), "hello", map[string]string{"name": "Vinohrady"})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(pdf, []byte("%PDF")) {
		t.Fatal("not a PDF")
	}
}
