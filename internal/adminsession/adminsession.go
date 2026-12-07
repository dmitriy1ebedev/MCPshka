// Package adminsession defines common Face ID validation.
package adminsession

import (
	"unicode"
	"unicode/utf8"
)

// ValidPurpose bounds the operator text shown on the Face ID page; the page
// renders it as text, never markup.
func ValidPurpose(s string) bool {
	if !utf8.ValidString(s) || utf8.RuneCountInString(s) > 300 {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}
