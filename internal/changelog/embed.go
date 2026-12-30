// Package changelog embeds the upstream release history used by /changelog and startup.
package changelog

import (
	_ "embed"
	"io"
	"unsafe"

	"github.com/Pi-in-Go/PiG/internal/zstdblob"
)

// The original Markdown is archived under docs/upstream.
//
//go:embed CHANGELOG.md.zst
var changelogFrame []byte

// Text decodes on demand so idle sessions do not retain the uncompressed document.
func Text() string {
	text, err := zstdblob.Decode(changelogFrame)
	if err != nil {
		panic("pig: embedded CHANGELOG.md.zst: " + err.Error())
	}
	// The decoded buffer is this call's own and is never written again, so the string takes it without a second copy of the whole changelog.
	return unsafe.String(unsafe.SliceData(text), len(text)) //nolint:gosec // G103: text is this call's own buffer and is never written again, so the string aliases it without a second 1 MB copy; nothing else holds the slice
}

// Reader decodes only as far as the caller reads.
func Reader() io.Reader {
	reader, err := zstdblob.NewReader(changelogFrame)
	if err != nil {
		panic("pig: embedded CHANGELOG.md.zst: " + err.Error())
	}
	return reader
}
