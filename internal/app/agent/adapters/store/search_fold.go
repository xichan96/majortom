package store

import (
	"strings"

	"golang.org/x/text/unicode/norm"
)

// Text folding and term extraction for the session search index
// (docs/designs/harness-borrowing.md §3.2). Both the indexed text and the query terms go
// through foldSearchText, so a match is a plain substring test on folded text.

// foldSearchText normalises text for indexing and querying: NFKC (so full-width ASCII and
// compatibility forms collapse) followed by lower-casing. The result is what both the index
// and the query terms are built from, so a match is a plain substring test on folded text.
func foldSearchText(s string) string {
	return strings.ToLower(norm.NFKC.String(s))
}

// searchTrigrams returns the distinct 3-rune windows of a folded string. Strings shorter than
// three runes yield nothing; they are handled by the CJK pair table or a linear scan.
func searchTrigrams(folded string) []string {
	r := []rune(folded)
	if len(r) < 3 {
		return nil
	}
	seen := make(map[string]struct{}, len(r)-2)
	out := make([]string, 0, len(r)-2)
	for i := 0; i+3 <= len(r); i++ {
		g := string(r[i : i+3])
		if _, ok := seen[g]; ok {
			continue
		}
		seen[g] = struct{}{}
		out = append(out, g)
	}
	return out
}

// searchCJKPairs returns the distinct adjacent CJK character pairs of a folded string. CJK
// text has no word boundaries, so a 1-2 character query cannot use trigrams; the pair table
// narrows those queries to the documents that contain the characters next to each other.
func searchCJKPairs(folded string) []string {
	r := []rune(folded)
	if len(r) < 2 {
		return nil
	}
	seen := make(map[string]struct{}, len(r)-1)
	out := make([]string, 0, len(r)-1)
	for i := 0; i+2 <= len(r); i++ {
		if !isCJK(r[i]) || !isCJK(r[i+1]) {
			continue
		}
		p := string(r[i : i+2])
		if _, ok := seen[p]; ok {
			continue
		}
		seen[p] = struct{}{}
		out = append(out, p)
	}
	return out
}

// isCJK reports whether a rune belongs to a CJK block that has no word boundaries.
func isCJK(r rune) bool {
	switch {
	case r >= 0x4E00 && r <= 0x9FFF: // CJK Unified Ideographs
		return true
	case r >= 0x3400 && r <= 0x4DBF: // CJK Extension A
		return true
	case r >= 0x3040 && r <= 0x30FF: // Hiragana + Katakana
		return true
	case r >= 0xAC00 && r <= 0xD7AF: // Hangul syllables
		return true
	case r >= 0xF900 && r <= 0xFAFF: // CJK Compatibility Ideographs
		return true
	}
	return false
}

// searchQueryTerms splits a query into folded terms, dropping empties and duplicates.
func searchQueryTerms(query string) []string {
	fields := strings.Fields(foldSearchText(query))
	out := make([]string, 0, len(fields))
	seen := make(map[string]struct{}, len(fields))
	for _, f := range fields {
		if _, ok := seen[f]; ok {
			continue
		}
		seen[f] = struct{}{}
		out = append(out, f)
	}
	return out
}

// utf16Len counts the UTF-16 code units of a string, matching JavaScript string indexing.
func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		if r > 0xFFFF {
			n += 2
		} else {
			n++
		}
	}
	return n
}
