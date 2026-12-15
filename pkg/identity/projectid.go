package identity

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// UnicodeProjectNames is the ability (MachineStatus.abilities) of a machine whose project ids may have
// letters of any script. One without it takes a-z, 0-9, '.', '_' and '-' only.
const UnicodeProjectNames = "unicode_project_names"

// maxProjectID is how many characters a project id has at most.
const maxProjectID = 64

// ProjectIDError says what a project id may be.
const ProjectIDError = "project id must be lowercase letters (of any script), digits, '.', '_' or '-', starting with a letter or digit"

// ProjectIDRune reports whether a project id may have r: a letter of any script that is not upper case, the
// marks written with letters, a digit, '.', '_' or '-'.
func ProjectIDRune(r rune) bool {
	if strings.ContainsRune("._-", r) {
		return true
	}
	// A variation selector is a mark too, but shows nothing of its own: an emoji leaves one behind.
	return unicode.In(r, unicode.Ll, unicode.Lo, unicode.Lm, unicode.Mn, unicode.Mc, unicode.Nd) && !unicode.Is(unicode.Variation_Selector, r)
}

// ValidProjectID reports whether id may name a project. It is in Unicode NFC, so that one name has one form.
func ValidProjectID(id string) bool {
	first, _ := utf8.DecodeRuneInString(id)
	return ProjectIDRune(first) && (unicode.IsLetter(first) || unicode.IsDigit(first)) &&
		utf8.RuneCountInString(id) <= maxProjectID && norm.NFC.IsNormalString(id) &&
		!strings.ContainsFunc(id, func(r rune) bool { return !ProjectIDRune(r) })
}

// ProjectIDFromFolder makes a project id of a folder's name, of at most limit characters: lower case, what an id
// can't have as dashes, "project" when nothing is left. anyScript: its machine has UnicodeProjectNames.
func ProjectIDFromFolder(folder string, anyScript bool, limit int) string {
	id := strings.Map(func(r rune) rune {
		if ProjectIDRune(r) && (anyScript || r < utf8.RuneSelf) {
			return r
		}
		return '-'
	}, norm.NFC.String(strings.ToLower(folder)))
	id = strings.TrimLeftFunc(id, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	if id == "" {
		return "project"
	}
	if rs := []rune(id); len(rs) > limit {
		id = string(rs[:limit])
	}
	return id
}
