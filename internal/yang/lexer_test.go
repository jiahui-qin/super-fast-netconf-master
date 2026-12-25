package yang

import (
	"errors"
	"strings"
	"testing"
)

func TestParseSourceLexing(t *testing.T) {
	src := `// leading comment
module m {
  yang-version 1.1;
  namespace "urn:test:m"; // trailing
  prefix m;
  /* block
     comment */
  description
    "line one
     line two";
  leaf s {
    type string {
      pattern 'abc' + 'def';
      length "1..6";
    }
    description "a\nb\t\"c\\d";
    default "a" + "b";
  }
  feature f {
    description 'single
                 quoted';
  }
}
`
	st, err := parseSource("/tmp/m.yang", src)
	if err != nil {
		t.Fatalf("parseSource: %v", err)
	}
	if st.Keyword != "module" || st.Arg != "m" || st.Line != 2 {
		t.Fatalf("top stmt = %+v", st)
	}
	if got := st.child("yang-version"); got == nil || got.Arg != "1.1" || got.Line != 3 {
		t.Fatalf("yang-version = %+v", got)
	}
	desc := st.child("description")
	if desc.Arg != "line one\nline two" {
		t.Fatalf("description folding = %q", desc.Arg)
	}
	leaf := st.child("leaf")
	typ := leaf.child("type")
	pat := typ.child("pattern")
	if pat.Arg != "abcdef" {
		t.Fatalf("concatenated pattern = %q", pat.Arg)
	}
	leafDesc := leaf.child("description")
	if leafDesc.Arg != "a\nb\t\"c\\d" {
		t.Fatalf("escapes = %q", leafDesc.Arg)
	}
	if def := leaf.child("default"); def.Arg != "ab" {
		t.Fatalf("concat default = %q", def.Arg)
	}
	feat := st.child("feature")
	if feat == nil {
		t.Fatal("missing feature")
	}
	// Single-quoted continuation strips indentation.
	fdesc := feat.child("description")
	if !strings.HasPrefix(fdesc.Arg, "single\n") || !strings.Contains(fdesc.Arg, "quoted") {
		t.Fatalf("single-quoted description = %q", fdesc.Arg)
	}
}

func TestParseSourceErrorsWithLine(t *testing.T) {
	cases := []struct {
		name string
		src  string
		line int
		want string
	}{
		{"unterminated string", "module m {\n  namespace \"urn:x;\n}\n", 2, "unterminated"},
		{"missing semicolon", "module m {\n  prefix m\n  namespace \"urn:x\";\n}\n", 3, "expected ';' or '{'"},
		{"unterminated block", "module m {\n  container c {\n    leaf x { type string; }\n", 2, "unterminated block"},
		{"unterminated comment", "module m {\n/* hello\n", 2, "unterminated block comment"},
		{"trailing garbage", "module m { prefix m; }\nleaf x;\n", 2, "unexpected"},
		{"invalid keyword", "module m {\n  prefix m;\n  1bad foo;\n}\n", 3, "invalid statement keyword"},
		{"empty source", "  // only comment\n", 1, "empty YANG source"},
		{"bad argument concat", "module m {\n  prefix m + ;\n}\n", 2, "expected string after '+'"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parseSource("/tmp/bad.yang", tc.src)
			if err == nil {
				t.Fatal("expected error")
			}
			var ye *Error
			if !errors.As(err, &ye) {
				t.Fatalf("error type %T, want *Error", err)
			}
			if ye.Line != tc.line {
				t.Fatalf("line = %d, want %d (%v)", ye.Line, tc.line, ye)
			}
			if ye.Origin != "/tmp/bad.yang" {
				t.Fatalf("origin = %q", ye.Origin)
			}
			if !strings.Contains(ye.Msg, tc.want) {
				t.Fatalf("msg %q does not contain %q", ye.Msg, tc.want)
			}
			if !strings.Contains(ye.Error(), "/tmp/bad.yang:") {
				t.Fatalf("Error() %q lacks origin:line", ye.Error())
			}
		})
	}
}

func TestParseSourceExtensionKeyword(t *testing.T) {
	src := `module m {
  prefix m;
  rc:yang-data template {
    container ignored {
      leaf x { type string; }
    }
  }
  leaf real { type string; }
}`
	st, err := parseSource("/tmp/ext.yang", src)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	ext := st.child("rc:yang-data")
	if ext == nil || ext.Arg != "template" || len(ext.Children) != 1 {
		t.Fatalf("extension stmt = %+v", ext)
	}
}
