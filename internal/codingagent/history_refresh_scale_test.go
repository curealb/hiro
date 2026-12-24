//go:build historyfts5

package codingagent

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// The active branch has a large common prefix. Measure time to the caller
// separately from catching the index up. Check the committed leaf directly
// so that a log fallback cannot hide a missing background update.
func BenchmarkHistoryRefresh(b *testing.B) {
	for _, change := range []string{"append", "branch"} {
		b.Run(change, func(b *testing.B) {
			h, _ := sqliteHistoryCorpus(b, 8)
			b.Cleanup(h.builder.Close)
			s := h.current
			appendText := func(text string) string {
				id, err := s.AppendMessage(mkUserMsg(text))
				if err != nil {
					b.Fatal(err)
				}
				return id
			}
			padding := strings.Repeat("worker log: abc ", 64)
			var root string
			for range 4096 {
				root = appendText(padding)
			}
			left := appendText("branch-marker left")
			if err := s.Branch(root); err != nil {
				b.Fatal(err)
			}
			right := appendText("branch-marker right")
			searchIndex(b, h, "branch-marker")
			db := inspectHistoryIndex(b, h)
			var first, ready time.Duration
			i := 0
			for b.Loop() {
				b.StopTimer()
				q, id := "branch-marker", left
				if change == "branch" {
					if err := s.Branch(id); err != nil {
						b.Fatal(err)
					}
					left, right = right, left
				} else {
					i++
					q = fmt.Sprintf("change-%08d", i)
					id = appendText(q)
				}
				b.StartTimer()
				start := time.Now()
				got, err := h.Search(b.Context(), HistorySearchRequest{Query: q})
				first += time.Since(start)
				h.builder.wg.Wait()
				ready += time.Since(start)
				b.StopTimer()
				if err != nil || got.Partial || len(got.Matches) != 1 || got.Matches[0].EntryID != id {
					b.Fatal(got, err)
				}
				var leaf string
				if err := db.QueryRow("SELECT leaf FROM sources WHERE session=?", s.ID()).Scan(&leaf); err != nil || leaf != id {
					b.Fatal(leaf, id, err)
				}
				b.StartTimer()
			}
			b.ReportMetric(float64(first)/float64(b.N)/1e6, "ms/first")
			b.ReportMetric(float64(ready)/float64(b.N)/1e6, "ms/ready")
		})
	}
}
