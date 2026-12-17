// Package shell quotes words for POSIX shell command lines.
package shell

import "strings"

// Quote puts s in single quotes, so the shell reads it as one word with
// nothing expanded.
func Quote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// QuoteIfNeeded is s as it is when every character is one the shell reads
// literally (letters, digits and _-./:@%+,), else Quote(s). Commands read
// better without needless quotes, and whitespace of any kind, globs,
// expansions and operators are always quoted.
func QuoteIfNeeded(s string) string {
	if s == "" {
		return Quote(s)
	}
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case strings.ContainsRune("_-./:@%+,", r):
		default:
			return Quote(s)
		}
	}
	return s
}
