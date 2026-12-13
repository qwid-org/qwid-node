package core

import (
	"strings"

	"github.com/wonabru/bip39"
)

// WordsWithPrefix lists at most max words of the phrase word list that start
// with prefix (letters only, any case), in the list's order, for completing a
// word while a phrase is typed. Nothing for fewer than two letters: there
// would be too many to help.
func WordsWithPrefix(prefix string, max int) []string {
	p := strings.ToLower(prefix)
	if len(p) < 2 {
		return nil
	}
	for _, c := range p {
		if c < 'a' || c > 'z' {
			return nil
		}
	}
	var out []string
	for _, w := range bip39.WordList {
		if len(out) >= max {
			break
		}
		if strings.HasPrefix(w, p) {
			out = append(out, w)
		}
	}
	return out
}
