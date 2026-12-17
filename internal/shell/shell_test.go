package shell

import "testing"

func TestQuoteIfNeeded(t *testing.T) {
	for in, want := range map[string]string{
		"/usr/local/bin/claude": "/usr/local/bin/claude",
		"":                      "''",
		"a b":                   "'a b'",
		"a\tb":                  "'a\tb'",
		"a\nb":                  "'a\nb'",
		"~/x":                   "'~/x'",
		"it's":                  `'it'\''s'`,
	} {
		if got := QuoteIfNeeded(in); got != want {
			t.Errorf("QuoteIfNeeded(%q) = %q, want %q", in, got, want)
		}
	}
}
