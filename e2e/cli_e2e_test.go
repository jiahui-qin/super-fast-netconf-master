//go:build e2e

package e2e

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func runCLI(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	cmd := exec.Command(lightyBin(t), args...)
	var out, errBuf bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	err := cmd.Run()
	code := 0
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else {
			t.Fatalf("run lighty %v: %v", args, err)
		}
	}
	return code, out.String(), errBuf.String()
}

var cliYangOKRe = regexp.MustCompile(`^OK modules=([0-9]+) module-set-id=([0-9a-f]{64})$`)

func TestCLIVersionAndUsage(t *testing.T) {
	code, out, errOut := runCLI(t, "version")
	if code != 0 {
		t.Fatalf("version exit = %d, stderr=%q", code, errOut)
	}
	if !regexp.MustCompile(`^lighty [^\n]+\n$`).MatchString(out) {
		t.Fatalf("version stdout = %q, want 'lighty <version>\\n'", out)
	}
	if errOut != "" {
		t.Errorf("version stderr = %q, want empty", errOut)
	}

	// Empty credentials are a usage error (exit 2), never READY.
	code, out, errOut = runCLI(t, "serve", "--models", modelsDir(t),
		"--netconf-addr", "127.0.0.1:0", "--restconf-addr", "127.0.0.1:0",
		"--username", "", "--password", "admin")
	if code != 2 {
		t.Fatalf("serve empty username exit = %d, want 2 (stderr=%q)", code, errOut)
	}
	if out != "" {
		t.Fatalf("serve empty username stdout = %q, want empty", out)
	}

	// Missing models directory fails with exit 1 and no READY.
	code, out, errOut = runCLI(t, "serve", "--models", filepath.Join(t.TempDir(), "nope"),
		"--netconf-addr", "127.0.0.1:0", "--restconf-addr", "127.0.0.1:0",
		"--username", "admin", "--password", "admin")
	if code != 1 {
		t.Fatalf("serve missing models exit = %d, want 1", code)
	}
	if strings.Contains(out, "LIGHTY READY") || out != "" {
		t.Fatalf("serve missing models stdout = %q, want empty (no READY)", out)
	}
	if errOut == "" {
		t.Error("serve missing models stderr empty, want diagnostic")
	}
}

func TestCLIYangValidateModels(t *testing.T) {
	code, out, errOut := runCLI(t, "yang", "validate", "--models", modelsDir(t))
	if code != 0 {
		t.Fatalf("yang validate exit = %d, stderr=%q", code, errOut)
	}
	lines := splitStdoutLines(out)
	if len(lines) != 1 {
		t.Fatalf("yang validate stdout = %q, want exactly one line", out)
	}
	m := cliYangOKRe.FindStringSubmatch(lines[0])
	if m == nil {
		t.Fatalf("yang validate stdout %q does not match OK modules=<n> module-set-id=<64 hex>", lines[0])
	}
	n, _ := strconv.Atoi(m[1])
	if n <= 0 {
		t.Fatalf("yang validate reported %d modules, want > 0", n)
	}

	// module-set-id is stable across identical loads.
	code2, out2, errOut2 := runCLI(t, "yang", "validate", "--models", modelsDir(t))
	if code2 != 0 {
		t.Fatalf("second yang validate exit = %d, stderr=%q", code2, errOut2)
	}
	if out2 != out {
		t.Fatalf("module-set-id not stable: %q vs %q", out, out2)
	}
}

func TestCLIYangValidateErrors(t *testing.T) {
	// Missing directory.
	code, out, errOut := runCLI(t, "yang", "validate", "--models", filepath.Join(t.TempDir(), "missing"))
	if code != 1 {
		t.Fatalf("missing models dir exit = %d, want 1", code)
	}
	if out != "" {
		t.Fatalf("missing models dir stdout = %q, want empty", out)
	}
	if errOut == "" {
		t.Error("missing models dir stderr empty, want diagnostic")
	}

	// Syntactically broken model in a temp dir: locatable failure, no OK.
	dir := t.TempDir()
	broken := "module broken {\n  yang-version 1.1;\n  namespace \"urn:example:broken\";\n  prefix br;\n"
	if err := os.WriteFile(filepath.Join(dir, "broken.yang"), []byte(broken), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, errOut = runCLI(t, "yang", "validate", "--models", dir)
	if code != 1 {
		t.Fatalf("broken model exit = %d, want 1 (stdout=%q stderr=%q)", code, out, errOut)
	}
	if out != "" {
		t.Fatalf("broken model stdout = %q, want empty", out)
	}
	if !strings.Contains(errOut, "broken") {
		t.Errorf("broken model stderr = %q, want diagnostic naming broken.yang/module", errOut)
	}
}
