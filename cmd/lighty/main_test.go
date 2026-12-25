package main

import (
	"bytes"
	"strings"
	"testing"

	"lighty-go/pkg/lighty"
)

func runCLI(args ...string) (int, string, string) {
	var out, errOut bytes.Buffer
	code := run(args, &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestVersionContract(t *testing.T) {
	code, out, errOut := runCLI("version")
	if code != 0 {
		t.Fatalf("version exit = %d, stderr=%q", code, errOut)
	}
	if want := "lighty " + lighty.Version + "\n"; out != want {
		t.Fatalf("version stdout = %q, want %q", out, want)
	}
	if errOut != "" {
		t.Fatalf("version stderr = %q", errOut)
	}
}

func TestUsageExitCodes(t *testing.T) {
	cases := [][]string{
		{},
		{"nope"},
		{"version", "extra"},
		{"serve", "--username", "", "--password", "admin"},
		{"serve", "--username", "admin", "--password", ""},
		{"yang"},
		{"yang", "validate"},
		{"yang", "validate", "--models", ""},
	}
	for _, args := range cases {
		code, out, _ := runCLI(args...)
		if code != 2 {
			t.Fatalf("args %v exit = %d, want 2 (stdout=%q)", args, code, out)
		}
		if out != "" {
			t.Fatalf("args %v wrote stdout %q, want empty", args, out)
		}
	}
}

func TestYangValidateStubFailsCleanly(t *testing.T) {
	code, out, errOut := runCLI("yang", "validate", "--models", "../../models")
	if code == 0 {
		t.Fatal("yang validate succeeded against stub, want failure")
	}
	if out != "" {
		t.Fatalf("failed yang validate wrote stdout %q, want empty", out)
	}
	if !strings.Contains(errOut, "not implemented") {
		t.Fatalf("stderr = %q, want not implemented diagnostic", errOut)
	}
}

func TestServeStubFailsWithoutReady(t *testing.T) {
	code, out, errOut := runCLI("serve", "--models", "../../models",
		"--netconf-addr", "127.0.0.1:0", "--restconf-addr", "127.0.0.1:0",
		"--username", "admin", "--password", "admin")
	if code != 1 {
		t.Fatalf("serve exit = %d, want 1", code)
	}
	if strings.Contains(out, "LIGHTY READY") {
		t.Fatalf("stub serve printed READY: %q", out)
	}
	if !strings.Contains(errOut, "not implemented") {
		t.Fatalf("stderr = %q, want not implemented diagnostic", errOut)
	}
}
