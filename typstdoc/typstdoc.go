// Package typstdoc renders PDF documents (contracts, invoices, diary
// exports) from Typst templates with the typst CLI, using only its embedded
// fonts so the output does not depend on the fonts of the machine.
package typstdoc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"time"
)

// ErrNoTypst means the typst binary is missing.
var ErrNoTypst = errors.New("typst binary not found")

// ErrUnknownTemplate means the template file does not exist.
var ErrUnknownTemplate = errors.New("unknown template")

// Renderer compiles <Dir>/<template>.typ from FS. Every file of Dir is
// copied next to it, so templates may import shared parts. The data is
// passed as JSON in sys.inputs.data.
type Renderer struct {
	FS      fs.FS
	Dir     string        // directory inside FS; "" for the root
	Bin     string        // path or name of the typst binary; default "typst"
	Timeout time.Duration // default 30s
}

// Render returns the PDF.
func (r Renderer) Render(ctx context.Context, template string, data any) ([]byte, error) {
	bin := r.Bin
	if bin == "" {
		bin = "typst"
	}
	if _, err := exec.LookPath(bin); err != nil {
		return nil, ErrNoTypst
	}
	dir := r.Dir
	if dir == "" {
		dir = "."
	}
	if _, err := fs.Stat(r.FS, path.Join(dir, template+".typ")); err != nil {
		return nil, fmt.Errorf("%w %q", ErrUnknownTemplate, template)
	}
	tmp, err := os.MkdirTemp("", "typstdoc-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	entries, err := fs.ReadDir(r.FS, dir)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		b, err := fs.ReadFile(r.FS, path.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		if err := os.WriteFile(filepath.Join(tmp, e.Name()), b, 0o600); err != nil {
			return nil, err
		}
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return nil, err
	}
	timeout := r.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	out := filepath.Join(tmp, "out.pdf")
	cmd := exec.CommandContext(ctx, bin, "compile", "--ignore-system-fonts", "--root", tmp,
		"--input", "data="+string(raw), filepath.Join(tmp, template+".typ"), out)
	if msg, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("typst: %v: %.500s", err, msg)
	}
	return os.ReadFile(out)
}
