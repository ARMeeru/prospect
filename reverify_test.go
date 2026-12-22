package main

import (
	"slices"
	"strings"
	"testing"
)

// The witness matcher once discarded 25 valid instances because Go appends a
// duration suffix to --- FAIL lines. These cases are the fixture for that bug.
func TestFailureWitness(t *testing.T) {
	a := "TestCalculateDistance_UnitsAgree"
	b := "TestConvertDistance_RoundTripsThroughMiles"
	aLine := "--- FAIL: " + a + " (0.01s)"
	bLine := "--- FAIL: " + b + " (0.00s)"
	cases := []struct {
		note        string
		log         string
		names       []string
		want        string
		wantMissing []string
	}{
		{
			note:  "top-level fail with duration suffix",
			log:   aLine + "\nFAIL",
			names: []string{a},
			want:  aLine,
		},
		{
			note:  "subtest fail of an expected test",
			log:   "--- FAIL: " + a + "/sub (0.00s)\nFAIL",
			names: []string{a},
			want:  "--- FAIL: " + a + "/sub (0.00s)",
		},
		{
			note:  "rapid-style multi-line failure",
			log:   bLine + "\n    x.go:10: disagreement\nFAIL",
			names: []string{b},
			want:  bLine,
		},
		{
			note:        "other test failed — not a witness for ours",
			log:         "--- FAIL: TestSomethingElse (0.01s)\nFAIL",
			names:       []string{a},
			wantMissing: []string{a},
		},
		{
			note:        "build failure has no assertion witness",
			log:         "# github.com/x/y [build failed]\nFAIL",
			names:       []string{a, b},
			wantMissing: []string{a, b},
		},
		{
			note:        "empty log",
			log:         "",
			names:       []string{a},
			wantMissing: []string{a},
		},
		{
			note:  "all required tests present",
			log:   bLine + "\n" + aLine + "\nFAIL",
			names: []string{a, b},
			want:  aLine + "\n" + bLine,
		},
		{
			note:        "one of two missing",
			log:         aLine + "\nFAIL",
			names:       []string{a, b},
			want:        aLine,
			wantMissing: []string{b},
		},
		{
			note:        "longer test name is not a subtest",
			log:         "--- FAIL: TestAB (0.00s)\nFAIL",
			names:       []string{"TestA"},
			wantMissing: []string{"TestA"},
		},
	}
	for _, c := range cases {
		got, missing := failureWitness(c.log, c.names)
		if got != c.want {
			t.Errorf("%s: witness = %q, want %q", c.note, got, c.want)
		}
		if !slices.Equal(missing, c.wantMissing) {
			t.Errorf("%s: missing = %v, want %v", c.note, missing, c.wantMissing)
		}
	}
}

func TestSanitizeTag(t *testing.T) {
	cases := map[string]string{
		"fix-pr171-fix-location-bind":         "prospect-rv-fix-pr171-fix-location-bind",
		"trailing-dash-":                      "prospect-rv-trailing-dash",
		"UPPER_and.dots":                      "prospect-rv-upper-and-dots",
		"---":                                 "prospect-rv",                // degenerate but valid
		"unicode-✓-name":                      "prospect-rv-unicode---name", // docker-legal: hyphens allowed mid-tag
		"fix-pr136-security-bounds-check-in-": "prospect-rv-fix-pr136-security-bounds-check-in",
	}
	for in, want := range cases {
		if got := sanitizeTag(in); got != want {
			t.Errorf("sanitizeTag(%q) = %q, want %q", in, got, want)
		}
	}
}

// Docker tag charset is [a-zA-Z0-9_][a-zA-Z0-9._-]{0,127}; the failure we
// guard against is a leading/trailing hyphen or an empty tag.
func TestSanitizeTagNeverInvalid(t *testing.T) {
	for _, name := range []string{"a-", "-a", "a--b", "", "A B C", "---"} {
		tag := sanitizeTag(name)
		if tag == "" || strings.HasPrefix(tag, "-") || strings.HasSuffix(tag, "-") {
			t.Errorf("sanitizeTag(%q) produced invalid docker tag %q", name, tag)
		}
	}
}
