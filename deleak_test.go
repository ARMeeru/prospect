package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStripDirectives(t *testing.T) {
	cases := []struct {
		note, in, wantContains string
		wantAbsent             string
	}{
		{
			note:         "directive as second sentence in a line (the #171 regression)",
			in:           "Exclude the unit and pagination values from the count query arguments. Add sqlmock coverage for location searches with and without text.",
			wantContains: "Exclude the unit and pagination values",
			wantAbsent:   "sqlmock",
		},
		{
			note:         "directive-only line",
			in:           "Add unit tests for the new path.",
			wantContains: "",
			wantAbsent:   "unit tests",
		},
		{
			note:         "behavior sentence mentioning tests without directive verb survives",
			in:           "Tests currently fail with a nil map. The endpoint should return 429.",
			wantContains: "should return 429",
			wantAbsent:   "",
		},
	}
	for _, c := range cases {
		got := stripDirectives(c.in)
		if c.wantContains != "" && !strings.Contains(got, c.wantContains) {
			t.Errorf("%s: output missing %q (got %q)", c.note, c.wantContains, got)
		}
		if c.wantAbsent != "" && strings.Contains(got, c.wantAbsent) {
			t.Errorf("%s: output should not contain %q (got %q)", c.note, c.wantAbsent, got)
		}
	}
}

func TestStripDirectivesEcho(t *testing.T) {
	read := func(name string) string {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join("testdata", "instructions", name))
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(raw))
	}

	// In #2599, "add" in the title and "test" in the next paragraph
	// are not a directive. Keep the email address and both paragraphs.
	raw := read("echo-pr2599.txt")
	for _, body := range []string{raw, cleanCommitBody(raw)} {
		if got := stripDirectives(body); got != body {
			t.Errorf("pr2599: changed unrelated text:\n%s", got)
		}
	}

	// The directive in #3023 runs past perf_bench_test.go and httptest.NewRequest
	// to the end of the benchmark paragraph. What follows describes tests and
	// stays (#54).
	body := cleanCommitBody(read("echo-pr3023.txt"))
	before, rest, found := strings.Cut(body, "Also add a general ServeHTTP/JSON benchmark suite")
	_, after, ended := strings.Cut(rest, "companion router PR.\n\n")
	if !found || !ended || !strings.Contains(after, "- RejectsTrailingData: documents that json.Unmarshal rejects") {
		t.Fatal("pr3023: missing benchmark directive or the text after it")
	}
	if got, want := stripDirectives(body), before+after; got != want {
		t.Errorf("pr3023: got %q, want %q", got, want)
	}
}

func TestStripDirectivesBoundaries(t *testing.T) {
	for _, in := range []string{
		"Keep this. Add coverage for app.config.go. Keep that.",
		"Keep this. Write tests for dev.team@example.org! Keep that.",
		"Keep this. Include https://example.org/a.b?q=1 in the test suite? Keep that.",
		"Keep this. Extend the\ncoverage in app_test.go. Add tests. Keep that.",
	} {
		if got, want := stripDirectives(in), "Keep this. Keep that."; got != want {
			t.Errorf("stripDirectives(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestStripDirectivesListAndParagraphBoundaries(t *testing.T) {
	for _, in := range []string{
		"* Add tests for issue #1739\n* Handle special trailing slash case only for a matching prefix.",
		"Add support for streaming\n  - The existing tests pass.",
		"Extend the API\r\n+ Keep the test helper.",
		"Add tests for the parser\n\nKeep this paragraph.",
		"Add a switch\n \t \nThe test server starts automatically.",
	} {
		if got := stripDirectives(in); got != in {
			t.Errorf("stripDirectives(%q) = %q, want unchanged", in, got)
		}
	}
}

func TestStripDirectivesClosingPunctuation(t *testing.T) {
	for _, in := range []string{
		`Keep this. "Add tests." Keep that.`,
		"Keep this. (Write tests!) Keep that.",
		"Keep this. [Include coverage?] Keep that.",
	} {
		if got, want := stripDirectives(in), "Keep this. Keep that."; got != want {
			t.Errorf("stripDirectives(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestMechanismVerbNominates(t *testing.T) {
	if !mechanismVerbRe.MatchString("Exclude the unit and pagination values from the count query arguments.") {
		t.Error("mechanism verb 'exclude' should nominate")
	}
	if mechanismVerbRe.MatchString("Search count returns wrong totals when pagination is applied.") {
		t.Error("behavior statement should not nominate")
	}
}
