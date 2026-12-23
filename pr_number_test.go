package main

import (
	"fmt"
	"testing"
)

// Real subjects from labstack/echo, except where noted.
func TestDiscoverPullRequestNumber(t *testing.T) {
	cases := []struct {
		subject string
		want    int
	}{
		{"fix(middleware): recognize x-gzip Content-Encoding in Decompress (#3260)", 3260},
		{"fix(bind): reject unsupported map value types (#3235) (#3238)", 3238},
		{"fix(middleware/static): don't double-unescape request path (#2599) (#3006)", 3006},
		// #3047 is the issue; the pull request was #3049.
		{"Implicitly registered group routes should be allowed overwritten in default routes. fix issue #3047", 0},
		{"handle errors in body dump middleware", 0},
		// Made up: the number belongs to the reverted pull request.
		{`Revert "fix: count (#12)"`, 0},
	}
	r := newTestRepo(t, "numbers")
	r.write("a.go", "package a\n")
	r.commit("2026-03-01T10:00:00 +0000", "chore: init")
	for i, c := range cases {
		r.write("a.go", fmt.Sprintf("package a\n\nconst N = %d\n", i))
		r.write(fmt.Sprintf("a%d_test.go", i), fmt.Sprintf("package a\n\nimport \"testing\"\n\nfunc TestN%d(t *testing.T) {}\n", i))
		r.commit(fmt.Sprintf("2026-03-02T10:%02d:00 +0000", i), c.subject)
	}
	cands, err := discover(r.root, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int{}
	for _, c := range cands {
		got[c.Subject] = c.PRNumber
	}
	if len(got) != len(cases) {
		t.Fatalf("found %d candidates, want %d", len(got), len(cases))
	}
	for _, c := range cases {
		if got[c.subject] != c.want {
			t.Errorf("pull request of %q = %d, want %d", c.subject, got[c.subject], c.want)
		}
	}
}
