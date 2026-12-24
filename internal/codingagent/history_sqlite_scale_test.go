//go:build historyfts5

package codingagent

import (
	"context"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

// Same scale and padding as test/historybench.BenchmarkHistoryScale. Add a
// single Chinese marker for short and long queries over the same evidence.
func sqliteHistoryCorpus(b *testing.B, sessions int) (*HistoryService, int64) {
	return sqliteHistoryCorpusWithPadding(b, sessions, strings.Repeat("worker log: abc ", 64))
}

func sqliteHistoryCorpusWithPadding(b *testing.B, sessions int, padding string) (*HistoryService, int64) {
	dir := b.TempDir()
	mgr := NewSessionManagerWithDir(dir, dir)
	var size int64
	for n := range sessions {
		old, err := mgr.Create(fmt.Sprintf("past-%03d", n), "")
		if err != nil {
			b.Fatal(err)
		}
		for i := range 1024 {
			id := n*1024 + i
			text := fmt.Sprintf("task-%04d %s", id, padding)
			if id == 512 {
				text += "内存泄漏"
			}
			if _, err := old.AppendMessage(mkUserMsg(text)); err != nil {
				b.Fatal(err)
			}
		}
		info, err := os.Stat(old.Path())
		if err != nil {
			b.Fatal(err)
		}
		size += info.Size()
	}
	live, err := mgr.Create("current", "")
	if err != nil {
		b.Fatal(err)
	}
	return NewHistoryService(live, dir), size
}

// All three arms run on the same fixture. Measure the full search response,
// excluding corpus setup, snapshot construction and result comparisons.
func BenchmarkHistorySQLite(b *testing.B) {
	for _, sessions := range []int{1, 16, 64} {
		b.Run(fmt.Sprintf("sessions-%d", sessions), func(b *testing.B) {
			h, size := sqliteHistoryCorpus(b, sessions)
			snap := buildHistorySnapshot(b, h)
			if snap.partial {
				b.Fatal("incomplete snapshot")
			}
			var version string
			if err := snap.db.QueryRowContext(b.Context(), "SELECT sqlite_version()").Scan(&version); err != nil {
				b.Fatal(err)
			}
			b.Logf("SQLite %s sessions=%d JSONL=%d projection=%d withFTS=%d projectTime=%s indexTime=%s", version, sessions, size, snap.projectBytes, snap.totalBytes, snap.projectTime, snap.indexTime)
			for _, tc := range []struct {
				name, query string
				count       int
			}{
				{"specific", "task-0512", 1},
				{"chinese", "内存泄漏", 1},
				{"short", "泄漏", 1},
				{"missing", "task-nonexistent", 0},
				{"common", "worker", 10},
			} {
				b.Run(tc.name, func(b *testing.B) {
					req := HistorySearchRequest{Query: tc.query}
					want, err := h.SearchJSONL(b.Context(), req)
					if err != nil || want.Partial || len(want.Matches) != tc.count || want.Truncated != (tc.name == "common") {
						b.Fatalf("invalid baseline: %+v %v", want, err)
					}
					run := func(name string, search func(context.Context, HistorySearchRequest) (HistorySearchResult, error)) {
						b.Run(name, func(b *testing.B) {
							ctx := b.Context()
							warm, err := search(ctx, req)
							if err != nil || !reflect.DeepEqual(warm, want) {
								b.Fatalf("warmup mismatch: %+v %v", warm, err)
							}
							b.ReportAllocs()
							var got HistorySearchResult
							for b.Loop() {
								got, err = search(ctx, req)
								if err != nil {
									b.Fatal(err)
								}
							}
							if !reflect.DeepEqual(got, want) {
								b.Fatalf("result mismatch: %+v", got)
							}
						})
					}
					run("JSONL", h.SearchJSONL)
					run("SQLite", func(ctx context.Context, r HistorySearchRequest) (HistorySearchResult, error) {
						return snap.search(ctx, r, false)
					})
					run("FTS5", func(ctx context.Context, r HistorySearchRequest) (HistorySearchResult, error) {
						return snap.search(ctx, r, true)
					})
				})
			}
		})
	}
}

// Include Han hits in every row to measure the cost of short-term postings,
// even when almost no rows contain the requested substring.
func BenchmarkHistoryChinese(b *testing.B) {
	padding := strings.Repeat("排查服务缓存异常，重试后请求成功。", 20)
	h, size := sqliteHistoryCorpusWithPadding(b, 16, padding)
	start := time.Now()
	first := searchIndex(b, h, "泄漏")
	elapsed := time.Since(start)
	if len(first.Matches) != 1 || first.Partial {
		b.Fatal(first)
	}
	info, err := os.Stat(h.indexPath())
	if err != nil {
		b.Fatal(err)
	}
	b.Logf("sessions=16 JSONL=%d index=%d firstSearch=%s", size, info.Size(), elapsed)
	for _, q := range []string{"漏", "泄漏", "故障", "缓存"} {
		b.Run(q, func(b *testing.B) {
			want, err := h.SearchJSONL(b.Context(), HistorySearchRequest{Query: q})
			if err != nil || want.Partial {
				b.Fatal(want, err)
			}
			var got HistorySearchResult
			for b.Loop() {
				got = searchIndex(b, h, q)
			}
			if !reflect.DeepEqual(got, want) {
				b.Fatalf("index=%+v JSONL=%+v", got, want)
			}
		})
	}
}

// BenchmarkHistoryIndex includes opening the persistent database, rediscovering
// logs, synchronization and the final visibility check. Fail on any fallback.
func BenchmarkHistoryIndex(b *testing.B) {
	for _, sessions := range []int{1, 16, 64} {
		b.Run(fmt.Sprintf("sessions-%d", sessions), func(b *testing.B) {
			h, size := sqliteHistoryCorpus(b, sessions)
			if _, err := h.current.AppendMessage(mkUserMsg("active session")); err != nil {
				b.Fatal(err)
			}
			start := time.Now()
			first := searchIndex(b, h, "task-0512")
			elapsed := time.Since(start)
			if len(first.Matches) != 1 || first.Partial {
				b.Fatal(first)
			}
			info, err := os.Stat(h.indexPath())
			if err != nil {
				b.Fatal(err)
			}
			b.Logf("sessions=%d JSONL=%d index=%d firstSearch=%s", sessions, size, info.Size(), elapsed)
			for _, tc := range []struct {
				name, query string
				count       int
			}{
				{"specific", "task-0512", 1}, {"common", "worker", 10}, {"short", "泄漏", 1}, {"append", "", 1},
			} {
				b.Run(tc.name, func(b *testing.B) {
					b.ReportAllocs()
					i := 0
					for b.Loop() {
						q := tc.query
						if tc.name == "append" {
							q = fmt.Sprintf("added-%08d", i)
							i++
							if _, err := h.current.AppendMessage(mkUserMsg(q)); err != nil {
								b.Fatal(err)
							}
						}
						got := searchIndex(b, h, q)
						if got.Partial || len(got.Matches) != tc.count || got.Truncated != (tc.name == "common") {
							b.Fatal(got)
						}
					}
				})
			}
		})
	}
}

// Measure the production cold path separately from BenchmarkHistoryIndex.
// Report time to the first JSONL result and time until both tasks complete,
// then require a real SQLite query to return the same complete response.
func BenchmarkHistoryAsync(b *testing.B) {
	for _, sessions := range []int{1, 16, 64} {
		b.Run(fmt.Sprintf("sessions-%d", sessions), func(b *testing.B) {
			h, _ := sqliteHistoryCorpus(b, sessions)
			b.Cleanup(h.builder.Close)
			if _, err := h.current.AppendMessage(mkUserMsg("active session")); err != nil {
				b.Fatal(err)
			}
			req := HistorySearchRequest{Query: "task-0512"}
			var first, ready, warm time.Duration
			for b.Loop() {
				b.StopTimer()
				if err := os.Remove(h.indexPath()); err != nil && !os.IsNotExist(err) {
					b.Fatal(err)
				}
				b.StartTimer()
				start := time.Now()
				got, err := h.Search(b.Context(), req)
				first += time.Since(start)
				if err != nil || got.Partial || len(got.Matches) != 1 {
					b.Fatal(got, err)
				}
				h.builder.wg.Wait()
				ready += time.Since(start)
				c, err := newHistorySearch(req)
				if err != nil {
					b.Fatal(err)
				}
				start = time.Now()
				indexed, err := h.indexedSearch(b.Context(), c)
				warm += time.Since(start)
				if err != nil || !reflect.DeepEqual(indexed, got) {
					b.Fatalf("index=%+v JSONL=%+v err=%v", indexed, got, err)
				}
			}
			b.ReportMetric(float64(first)/float64(b.N)/1e6, "ms/first")
			b.ReportMetric(float64(ready)/float64(b.N)/1e6, "ms/ready")
			b.ReportMetric(float64(warm)/float64(b.N)/1e6, "ms/warm")
		})
	}
}

// Restore an otherwise current database to v1 before each query. Time the
// caller's wait separately from the point at which v2 is fully committed.
func BenchmarkHistoryUpgrade(b *testing.B) {
	for _, tc := range []struct {
		name, query, padding string
		sessions             int
	}{
		{"specific", "task-0512", strings.Repeat("worker log: abc ", 64), 64},
		{"short", "泄漏", strings.Repeat("排查服务缓存异常，重试后请求成功。", 20), 16},
	} {
		b.Run(tc.name, func(b *testing.B) {
			h, _ := sqliteHistoryCorpusWithPadding(b, tc.sessions, tc.padding)
			b.Cleanup(h.builder.Close)
			req := HistorySearchRequest{Query: tc.query}
			want := searchIndex(b, h, tc.query)
			if want.Partial || len(want.Matches) != 1 {
				b.Fatal(want)
			}
			db := inspectHistoryIndex(b, h)
			var first, ready time.Duration
			for b.Loop() {
				b.StopTimer()
				if _, err := db.Exec(restoreHistoryV1SQL); err != nil {
					b.Fatal(err)
				}
				b.StartTimer()
				start := time.Now()
				got, err := h.Search(b.Context(), req)
				first += time.Since(start)
				h.builder.wg.Wait()
				ready += time.Since(start)
				b.StopTimer()
				if err != nil || !reflect.DeepEqual(got, want) {
					b.Fatalf("first=%+v want=%+v err=%v", got, want, err)
				}
				var version int
				if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != 2 {
					b.Fatalf("version=%d err=%v", version, err)
				}
				if warm := searchIndex(b, h, tc.query); !reflect.DeepEqual(warm, want) {
					b.Fatalf("upgraded=%+v want=%+v", warm, want)
				}
				b.StartTimer()
			}
			b.ReportMetric(float64(first)/float64(b.N)/1e6, "ms/first")
			b.ReportMetric(float64(ready)/float64(b.N)/1e6, "ms/ready")
		})
	}
}
