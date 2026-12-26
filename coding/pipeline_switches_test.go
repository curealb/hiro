//go:build !race && unix

package coding

import (
	"runtime"
	"testing"
)

// Count the marginal coroutine switches of one more streamed delta. The
// provider and the consumer each transfer control twice through the serving
// goroutine. Network buffering varies between runs, so measure HTTP body
// reads separately, including the ones served without waiting on a socket.
func TestStreamSwitchesPerDelta(t *testing.T) {
	procs := runtime.GOMAXPROCS(1)
	t.Cleanup(func() { runtime.GOMAXPROCS(procs) })
	const n = 1_000
	for _, mode := range []struct {
		name     string
		provider pipelineProvider
		ceiling  float64
	}{{"text", pipelineFaux, 4}, {"openai_text", pipelineOpenAI, 4}} {
		t.Run(mode.name, func(t *testing.T) {
			small := pipelineWakes(t, mode.provider, n, 0)
			large := pipelineWakes(t, mode.provider, 2*n, 0)
			switches := float64(large.switches-small.switches) / n
			reads := float64(large.readSwitches-small.readSwitches) / n
			t.Logf("%.3f coroutine switches, %.3f more in HTTP body reads, %.2f wakes per delta", switches, reads, float64(large.wakes-small.wakes)/n)
			if switches > mode.ceiling {
				t.Errorf("%.3f coroutine switches per delta, want at most %v", switches, mode.ceiling)
			}
			// At most one read per delta, including a resume and yield by
			// waitBody when the socket is empty.
			if mode.provider == pipelineOpenAI && (small.readSwitches == 0 || large.readSwitches == 0) {
				t.Fatal("trace did not identify the HTTP body read coroutine")
			}
			if reads > 4 {
				t.Errorf("%.3f HTTP body read switches per delta, want at most 4", reads)
			}
		})
	}
}
