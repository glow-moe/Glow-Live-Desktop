package clips

import (
	"fmt"
	"runtime"
	"time"
)

// heartbeatEvery is how often a recording app writes "alive" to its log.
// 12-15 the app and its launcher vanished mid-match with nothing in any log;
// the last of these lines says when it went and what it was using then.
const heartbeatEvery = 30 * time.Second

// Heartbeat writes a line to logf every 30 seconds while the buffer records.
// It never returns.
func (m *Manager) Heartbeat(logf func(string, ...any)) {
	for range time.Tick(heartbeatEvery) {
		if line := m.heartbeatLine(); line != "" {
			logf("%s", line)
		}
	}
}

// heartbeatLine is the "alive" line, "" while nothing records.
func (m *Manager) heartbeatLine() string {
	m.mu.Lock()
	rec, game := m.rec, m.game
	m.mu.Unlock()
	if rec == nil || !rec.alive() {
		return ""
	}
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	line := fmt.Sprintf("clips: alive in %s, go heap %d MB sys %d MB goroutines %d", game, ms.HeapAlloc>>20, ms.Sys>>20, runtime.NumGoroutine())
	if ws, priv, ok := procMem(selfPID()); ok {
		line += fmt.Sprintf(", app %d MB (private %d MB)", ws>>20, priv>>20)
	}
	if ws, priv, ok := procMem(rec.pid()); ok {
		line += fmt.Sprintf(", ffmpeg %d MB (private %d MB)", ws>>20, priv>>20)
	}
	if free := freeRAM(); free > 0 {
		line += fmt.Sprintf(", PC free %d MB", free>>20)
	}
	return line
}
