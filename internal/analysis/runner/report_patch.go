package runner

import (
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"
)

// reviseReport can only publish a new report through the same quota and
// exclusive-create path as save_report. No patch header is ever opened.
func (s *Session) reviseReport(a arguments) (string, error) {
	if !slices.Contains(s.Config.Tools, "save_report") {
		return "", errors.New("apply_patch requires save_report")
	}
	if a.Name == "" || len(a.Patch) > 1<<20 || !utf8.ValidString(a.Patch) || strings.ContainsRune(a.Patch, 0) {
		return "", errors.New("expected a new report name and a UTF-8 patch of at most 1 MiB")
	}
	f, err := s.workspace.OpenReport(a.ID)
	if err != nil {
		return "", err
	}
	defer f.Close()
	limit := int64(s.Config.Results.MaxArtifactMiB) << 20
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return "", err
	}
	if int64(len(data)) > limit || !utf8.Valid(data) {
		return "", errors.New("invalid or oversized source report")
	}
	body, err := patchReport(string(data), filepath.Base(f.Name()), a.Patch)
	if err != nil {
		return "", err
	}
	id, err := s.workspace.Save(a.Name, body)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("Saved %q (id %s)", a.Name, id), nil
}

// Match complete lines against the original report. Ambiguous, overlapping
// and out-of-order hunks fail before any output is created.
func patchReport(body, source, patch string) (string, error) {
	patch = strings.TrimSuffix(strings.ReplaceAll(patch, "\r\n", "\n"), "\n")
	if strings.HasPrefix(patch, "*** Begin Patch") {
		var ok bool
		patch, ok = strings.CutPrefix(patch, "*** Begin Patch\n*** Update File: "+source+"\n")
		if !ok {
			return "", errors.New("patch must update only the original report name")
		}
		patch, ok = strings.CutSuffix(patch, "\n*** End Patch")
		if !ok {
			return "", errors.New("missing patch footer")
		}
	}
	// Add boundary delimiters for exact matches at the first and last lines.
	eol := "\n"
	if strings.Contains(body, "\r\n") {
		eol = "\r\n"
	}
	doc := "\n" + body
	finalNL := strings.HasSuffix(body, "\n")
	if !finalNL {
		doc += eol
	}
	var out, old, next strings.Builder
	pos := 1
	hunks := 0
	apply := func() error {
		if old.Len() == 0 || old.String() == next.String() {
			return errors.New("each @@ hunk needs matching context or removed lines and a change")
		}
		needle := "\n" + old.String()
		start := strings.Index(doc, needle) + 1
		if start == 0 || start < pos || strings.Contains(doc[start:], needle) {
			return errors.New("expected unique matching report lines in order")
		}
		out.WriteString(doc[pos:start])
		out.WriteString(next.String())
		pos = start + old.Len()
		old.Reset()
		next.Reset()
		return nil
	}
	for line := range strings.SplitSeq(patch, "\n") {
		if line == "@@" || strings.HasPrefix(line, "@@ ") {
			if hunks > 0 {
				if err := apply(); err != nil {
					return "", err
				}
			}
			hunks++
			if hunks > 32 {
				return "", errors.New("at most 32 report hunks per patch")
			}
			continue
		}
		if hunks == 0 || line == "" || !strings.ContainsRune(" +-", rune(line[0])) {
			return "", errors.New("expected @@ followed by lines beginning with space, - or +")
		}
		if line[0] != '+' {
			old.WriteString(line[1:])
			old.WriteString(eol)
		}
		if line[0] != '-' {
			next.WriteString(line[1:])
			next.WriteString(eol)
		}
	}
	if err := apply(); err != nil {
		return "", err
	}
	out.WriteString(doc[pos:])
	if !finalNL {
		return strings.TrimSuffix(out.String(), eol), nil
	}
	return out.String(), nil
}
