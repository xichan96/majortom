package cellbuf

import (
	"github.com/xichan96/majortom/internal/pkg/charmbracelet/colorprofile"
)

// ConvertLink converts a hyperlink to respect the given color profile.
func ConvertLink(h Link, p colorprofile.Profile) Link {
	if p == colorprofile.NoTTY {
		return Link{}
	}

	return h
}
