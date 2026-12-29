package clips

import (
	"strings"
	"time"
)

// Some PCs take an encoder for the few frames it's tried on and then lose it
// seconds into the real recording (12-19: Intel Quick Sync, twenty times in
// eleven minutes, so the clip key never had anything to save; it was the mic).
// crashGuard notices and lets things go one at a time, what matters least
// first: the mic, then the encoder (the CPU last), then all sound.

// cpuEncoder works on every PC, so it's never given up on.
const cpuEncoder = "CPU (x264)"

const (
	earlyCrash = 20 * time.Second // a recorder gone sooner than this never really ran
	crashTries = 2                // early crashes in a row before something else is tried
)

// crashGuard lives as long as the app runs: a start later tries everything
// again (a driver may have been updated).
type crashGuard struct {
	enc   string // the encoder that crashed early last
	n     int    // how many times in a row
	bad   map[string]bool
	noMic bool // record without the mic
	mute  bool // record without any sound
}

// died takes a recorder that ended by itself and says when to start again.
func (g *crashGuard) died(enc string, audio, mic bool, lived time.Duration, why string) time.Duration {
	if lived >= earlyCrash || screenLost(why) {
		g.enc, g.n = "", 0
		return 30 * time.Second
	}
	if enc != g.enc {
		g.enc, g.n = enc, 0
	}
	if g.n++; g.n < crashTries {
		return 3 * time.Second
	}
	g.enc, g.n = "", 0
	switch {
	case mic && !g.noMic:
		// Sound isn't part of an encoder's trial, and a mic is the likelier
		// half of it to misbehave.
		g.noMic = true
		return time.Second
	case enc != cpuEncoder:
		if g.bad == nil {
			g.bad = map[string]bool{}
		}
		g.bad[enc] = true
		return time.Second
	case audio && !g.mute:
		// Every encoder down to the CPU: then it was the sound, and the GPU
		// gets its turn back.
		g.mute, g.bad = true, nil
		return time.Second
	}
	// Nothing left to change: from the start in a while.
	g.mute, g.noMic, g.bad = false, false, nil
	return 5 * time.Minute
}

// screenLost: Windows took the screen grab away (the game changed how it
// draws, a sign-in prompt). No other encoder would do better.
func screenLost(why string) bool {
	why = strings.ToLower(why)
	return strings.Contains(why, "ddagrab") || strings.Contains(why, "gfxcapture")
}

// lastLines is the end of ffmpeg's output on one line, for the log.
func lastLines(b []byte, n int) string {
	var out []string
	for _, l := range strings.Split(string(b), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	if len(out) > n {
		out = out[len(out)-n:]
	}
	return strings.Join(out, " | ")
}
