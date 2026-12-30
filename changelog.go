// Package pig retains the original Go API for reading the bundled changelog.
package pig

import (
	"io"

	"github.com/Pi-in-Go/PiG/internal/changelog"
)

// Changelog returns the complete release history.
func Changelog() string { return changelog.Text() }

// ChangelogReader streams the release history without decoding it all up front.
func ChangelogReader() io.Reader { return changelog.Reader() }
