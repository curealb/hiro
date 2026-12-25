package codingagent

import "math"

// The header sprite faces the camera during the shuffle phase. Use the same
// colored blocks for both poses, including for sprites supplied by extensions.
const (
	pigRunStep = logoPuzzleStep / 3
	pigRunFade = 0.6
)

// Offsets in sprite pixels for one stride, alternating the lifted side.
var pigRunFrames = [...]struct{ x, y float64 }{
	{-0.5, 0}, {0, -0.5}, {0.5, 0}, {0, -0.5},
}

type pigRunner struct {
	facing float64 // fraction of the turn toward the camera
	mix    float64 // fraction of dots drawn in this pose
	local  float64 // seconds into the current run
}

func (a *pigLogoAnimation) runner(time float64) *pigRunner {
	// Only clicks on the header logo start a run.
	if !a.model.origin {
		return nil
	}
	if a.exit != nil {
		run := a.exit.run
		if run == nil {
			return nil
		}
		since := a.now().Sub(a.exit.start).Seconds()
		fade := 1 - logoSmooth(since/pigRunFade)
		if fade <= 0 {
			return nil
		}
		local := run.local + since
		return &pigRunner{facing: run.facing * fade, mix: run.mix * fade, local: local}
	}
	local, ok := a.runTime(time)
	if !ok {
		return nil
	}
	weight := logoSmooth(local/pigRunFade) * (1 - logoSmooth((local-(logoShuffleEnd-pigRunFade))/pigRunFade))
	if weight <= 0 {
		return nil
	}
	return &pigRunner{
		facing: weight,
		mix:    weight,
		local:  local,
	}
}

// Turn toward the nearest front view and ease the zoom and stride in and out.
func (r *pigRunner) pose(head logoPose) logoPose {
	turn := math.Pi * 2
	//portlint:allow fusedmuladd D87: the sprite's stride has no Pi counterpart.
	head.yaw += (math.Round(head.yaw/turn)*turn - head.yaw) * r.facing
	head.pitch *= 1 - r.facing
	head.roll *= 1 - r.facing
	head.scale *= 1 + r.facing
	frame := pigRunFrames[int(r.local/pigRunStep)%len(pigRunFrames)]
	step := pigLogoPixel * head.scale * r.facing
	head.centerX += frame.x * step
	head.centerY += frame.y * step
	return head
}

// pigRunDotThreshold is a dot's place in the dissolve between the two poses.
func pigRunDotThreshold(dot int) float64 {
	return logoHash(float64(dot)*0.7548776662 + 0.5698402910) //portlint:allow fusedmuladd D87: no Pi counterpart
}

// runTime is the time since the run started in the current puzzle cycle, and whether the sprite is running.
func (a *pigLogoAnimation) runTime(time float64) (float64, bool) {
	if a.exit != nil || time < logoPuzzleStart {
		return 0, false
	}
	cycle := math.Floor((time - logoPuzzleStart) / logoPuzzleCycle)
	local := time - logoPuzzleStart - float64(cycle*logoPuzzleCycle)
	return local, local < logoShuffleEnd
}
