package main

import (
	"os/exec"
	"strings"
	"testing"
)

func headSha(t *testing.T, r *testRepo) string {
	t.Helper()
	cmd := exec.Command("git", "rev-parse", "HEAD")
	cmd.Dir = r.root
	cmd.Env = []string{"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null"}
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git rev-parse: %v", err)
	}
	return strings.TrimSpace(string(out))
}

func changedSymbolsFor(t *testing.T, base, fixed string) []string {
	t.Helper()
	r := newTestRepo(t, "changed-symbols")
	r.write("a.go", base)
	r.commit("2026-01-01T00:00:00Z", "base")
	r.write("a.go", fixed)
	r.commit("2026-01-02T00:00:00Z", "fix")
	syms, err := changedSymbols(r.root, headSha(t, r), []string{"a.go"})
	if err != nil {
		t.Fatalf("changedSymbols: %v", err)
	}
	return syms
}

func TestChangedSymbolsUsesEnclosingDecl(t *testing.T) {
	base := `package a

func first() {}

func second() int {
	return 1
}

var counter = 0
`
	fixed := `package a

func first() {}

func second() int64 {
	return 1
}

var counter = 5
`
	got := changedSymbolsFor(t, base, fixed)
	want := []string{"second"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("changedSymbols = %v, want %v", got, want)
	}
}

func TestChangedSymbolsChangeCases(t *testing.T) {
	cases := []struct {
		name, base, fixed string
		want              string
	}{
		{
			name: "change inside function body only",
			base: `package a

func first() {}

func second() int {
	return 1
}
`,
			fixed: `package a

func first() {}

func second() int {
	return 2
}
`,
			want: "second",
		},
		{
			name: "deletion inside a function",
			base: `package a

func second() int {
	x := 1
	return x
}
`,
			fixed: `package a

func second() int {
	return 1
}
`,
			want: "second",
		},
		{
			name: "deletion of top-level var before function",
			base: `package a

var obsolete = 1

func keep() {
	return
}
`,
			fixed: `package a


func keep() {
	return
}
`,
			want: "",
		},
		{
			name: "deleted whole function between functions",
			base: `package a

func first() {}

func removed() {
	_ = 2
}

func third() {}
`,
			fixed: `package a

func first() {}

func third() {}
`,
			want: "",
		},
		{
			name: "hunk that does not start at line 1",
			base: `package a

const alpha = 1

const beta = 2

const gamma = 3

func second() int {
	return 1
}
`,
			fixed: `package a

const alpha = 1

const beta = 2

const gamma = 3

func second() int {
	return 2
}
`,
			want: "second",
		},
		{
			name: "removed call inside a function",
			base: `package a

func caller() {
	a()
	b()
}
`,
			fixed: `package a

func caller() {
	a()
}
`,
			want: "caller",
		},
		{
			name: "top-level var directly above function",
			base: `package a

func keep() int {
	return 1
}
var obsolete = 1
func other() {}
`,
			fixed: `package a

func keep() int {
	return 1
}
func other() {}
`,
			want: "",
		},
		{
			name: "top-level var directly below function",
			base: `package a

func first() {
	a()
}
var obsolete = 1
func keep() int {
	return 1
}
`,
			fixed: `package a

func first() {
	a()
}
func keep() int {
	return 1
}
`,
			want: "",
		},
		{
			name: "three consecutive one-line functions, middle changed",
			base: `package a

func first() { a1() }
func middle() { a2() }
func third() { a3() }
`,
			fixed: `package a

func first() { a1() }
func middle() { b2() }
func third() { a3() }
`,
			want: "middle",
		},
		{
			name:  "change at end of file without final newline",
			base:  "package a\n\nfunc tail() { a() }",
			fixed: "package a\n\nfunc tail() { b() }",
			want:  "tail",
		},
		{
			name: "function below a line directive",
			base: `package a

//line generated.go:100
func below() int {
	return 1
}
`,
			fixed: `package a

//line generated.go:100
func below() int {
	return 2
}
`,
			want: "below",
		},
		{
			name: "short function name keeps the length filter",
			base: `package a

func fn() int {
	return 1
}
`,
			fixed: `package a

func fn() int {
	return 2
}
`,
			want: "",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := changedSymbolsFor(t, c.base, c.fixed)
			var want []string
			if c.want != "" {
				want = []string{c.want}
			}
			if strings.Join(got, ",") != strings.Join(want, ",") {
				t.Fatalf("changedSymbols = %v, want %v", got, want)
			}
		})
	}
}
