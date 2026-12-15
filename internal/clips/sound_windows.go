//go:build windows

package clips

import (
	"encoding/binary"
	"math"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The "got it" sound when a clip starts saving: two short soft tones, made
// here (no sound file), played without waiting. Quiet on purpose: it ends up
// in the clip too.

var (
	winmm         = windows.NewLazySystemDLL("winmm.dll")
	procPlaySound = winmm.NewProc("PlaySoundW")
	clickOnce     sync.Once
	clickWAV      []byte
)

const (
	sndAsync     = 0x0001
	sndNoDefault = 0x0002
	sndMemory    = 0x0004
)

// wavTones is a 16-bit mono WAV of the tones (Hz) one after another.
func wavTones(rate int, ms int, vol float64, tones ...float64) []byte {
	per := rate * ms / 1000
	n := per * len(tones)
	data := make([]byte, 0, n*2)
	for ti, f := range tones {
		for i := 0; i < per; i++ {
			env := math.Min(1, math.Min(float64(i)/(float64(per)*0.15), float64(per-i)/(float64(per)*0.4))) // soft in, softer out
			v := math.Sin(2*math.Pi*f*float64(ti*per+i)/float64(rate)) * vol * env
			data = binary.LittleEndian.AppendUint16(data, uint16(int16(v*32767)))
		}
	}
	h := make([]byte, 44)
	copy(h[0:], "RIFF")
	binary.LittleEndian.PutUint32(h[4:], uint32(36+len(data)))
	copy(h[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(h[16:], 16)
	binary.LittleEndian.PutUint16(h[20:], 1)
	binary.LittleEndian.PutUint16(h[22:], 1)
	binary.LittleEndian.PutUint32(h[24:], uint32(rate))
	binary.LittleEndian.PutUint32(h[28:], uint32(rate*2))
	binary.LittleEndian.PutUint16(h[32:], 2)
	binary.LittleEndian.PutUint16(h[34:], 16)
	copy(h[36:], "data")
	binary.LittleEndian.PutUint32(h[40:], uint32(len(data)))
	return append(h, data...)
}

// shotSound: one short higher blip for a screenshot.
func shotSound() {
	shotOnce.Do(func() { shotWAV = wavTones(44100, 45, 0.2, 2093) })
	_, _, _ = procPlaySound.Call(uintptr(unsafe.Pointer(&shotWAV[0])), 0, sndMemory|sndAsync|sndNoDefault)
}

var (
	shotOnce sync.Once
	shotWAV  []byte
)

func clickSound() {
	clickOnce.Do(func() { clickWAV = wavTones(44100, 70, 0.22, 1175, 1568) })
	_, _, _ = procPlaySound.Call(uintptr(unsafe.Pointer(&clickWAV[0])), 0, sndMemory|sndAsync|sndNoDefault)
}
