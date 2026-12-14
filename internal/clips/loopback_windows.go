//go:build windows

package clips

import (
	"errors"
	"fmt"
	"io"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The game's sound: WASAPI loopback on the default output device, what the
// member hears. Raw COM calls so the app needs no audio library.

var (
	ole32                = windows.NewLazySystemDLL("ole32.dll")
	procCoInitializeEx   = ole32.NewProc("CoInitializeEx")
	procCoUninitialize   = ole32.NewProc("CoUninitialize")
	procCoCreateInstance = ole32.NewProc("CoCreateInstance")
	procCoTaskMemFree    = ole32.NewProc("CoTaskMemFree")
)

var (
	clsidMMDeviceEnumerator = windows.GUID{Data1: 0xBCDE0395, Data2: 0xE52F, Data3: 0x467C, Data4: [8]byte{0x8E, 0x3D, 0xC4, 0x57, 0x92, 0x91, 0x69, 0x2E}}
	iidIMMDeviceEnumerator  = windows.GUID{Data1: 0xA95664D2, Data2: 0x9614, Data3: 0x4F35, Data4: [8]byte{0xA7, 0x46, 0xDE, 0x8D, 0xB6, 0x36, 0x17, 0xE6}}
	iidIAudioClient         = windows.GUID{Data1: 0x1CB9AD4C, Data2: 0xDBFA, Data3: 0x4C32, Data4: [8]byte{0xB1, 0x78, 0xC2, 0xF5, 0x68, 0xA7, 0x03, 0xB2}}
	iidIAudioCaptureClient  = windows.GUID{Data1: 0xC8ADBD64, Data2: 0xE71E, Data3: 0x48A0, Data4: [8]byte{0xA4, 0xDE, 0x18, 0x5C, 0x39, 0x5C, 0xD3, 0x17}}
	subtypeFloat            = windows.GUID{Data1: 0x00000003, Data2: 0x0000, Data3: 0x0010, Data4: [8]byte{0x80, 0x00, 0x00, 0xAA, 0x00, 0x38, 0x9B, 0x71}}
)

const (
	clsctxAll             = 0x17
	audclntStreamLoopback = 0x00020000
	audclntBufferSilent   = 0x2
	waveFormatIEEEFloat   = 0x0003
	waveFormatPCM         = 0x0001
	waveFormatExtensible  = 0xFFFE
	bufferHns             = 2_000_000 // 200 ms
	rpcEChangedMode       = 0x80010106
	sFalse                = 1
)

type waveFormatEx struct {
	FormatTag      uint16
	Channels       uint16
	SamplesPerSec  uint32
	AvgBytesPerSec uint32
	BlockAlign     uint16
	BitsPerSample  uint16
	Size           uint16
}

// com is a COM interface pointer: the object starts with its method table.
type com struct{ vtbl *[32]uintptr }

// call invokes method idx of a COM object.
func call(obj *com, idx int, args ...uintptr) uintptr {
	r, _, _ := syscall.SyscallN(obj.vtbl[idx], append([]uintptr{uintptr(unsafe.Pointer(obj))}, args...)...)
	return r
}

func release(obj *com) {
	if obj != nil {
		call(obj, 2)
	}
}

func failed(hr uintptr) bool { return int32(hr) < 0 }

type loopback struct {
	format   string // ffmpeg's name for the sample format
	rate     int
	channels int
	block    int // bytes per frame

	ready chan error
	start chan io.Writer
	quit  chan struct{}
	once  sync.Once
	wg    sync.WaitGroup

	// Set up on the capture thread and used only there.
	client, capture *com
}

// openLoopback opens the default output for loopback and reports its format.
// Capture runs on its own locked thread (COM objects stay on the thread that
// made them) once pump is called.
func openLoopback() (*loopback, error) {
	l := &loopback{ready: make(chan error, 1), quit: make(chan struct{}), start: make(chan io.Writer, 1)}
	l.wg.Add(1)
	go l.thread()
	if err := <-l.ready; err != nil {
		l.close()
		return nil, err
	}
	return l, nil
}

func (l *loopback) thread() {
	defer l.wg.Done()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	hr, _, _ := procCoInitializeEx.Call(0, 0) // multithreaded
	if failed(hr) && hr != rpcEChangedMode {
		l.ready <- fmt.Errorf("CoInitializeEx %#x", hr)
		return
	}
	if hr == 0 || hr == sFalse {
		defer procCoUninitialize.Call()
	}
	if err := l.setup(); err != nil {
		l.ready <- err
		return
	}
	defer release(l.capture)
	defer release(l.client)
	l.ready <- nil

	var w io.Writer
	select {
	case w = <-l.start:
	case <-l.quit:
		return
	}
	l.capturing(w)
}

func (l *loopback) setup() error {
	var enum *com
	hr, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(&clsidMMDeviceEnumerator)), 0, clsctxAll,
		uintptr(unsafe.Pointer(&iidIMMDeviceEnumerator)), uintptr(unsafe.Pointer(&enum)))
	if failed(hr) {
		return fmt.Errorf("no audio devices (%#x)", hr)
	}
	defer release(enum)
	var dev *com
	if hr := call(enum, 4, 0 /* eRender */, 0 /* eConsole */, uintptr(unsafe.Pointer(&dev))); failed(hr) {
		return fmt.Errorf("no sound output (%#x)", hr)
	}
	defer release(dev)
	if hr := call(dev, 3, uintptr(unsafe.Pointer(&iidIAudioClient)), clsctxAll, 0, uintptr(unsafe.Pointer(&l.client))); failed(hr) {
		return fmt.Errorf("audio client (%#x)", hr)
	}
	var wf *waveFormatEx
	if hr := call(l.client, 8, uintptr(unsafe.Pointer(&wf))); failed(hr) || wf == nil {
		return fmt.Errorf("mix format (%#x)", hr)
	}
	defer procCoTaskMemFree.Call(uintptr(unsafe.Pointer(wf)))
	isFloat := wf.FormatTag == waveFormatIEEEFloat
	if wf.FormatTag == waveFormatExtensible && wf.Size >= 22 {
		sub := (*windows.GUID)(unsafe.Add(unsafe.Pointer(wf), 24))
		isFloat = *sub == subtypeFloat
	} else if wf.FormatTag != waveFormatIEEEFloat && wf.FormatTag != waveFormatPCM {
		return fmt.Errorf("sound format %#x", wf.FormatTag)
	}
	switch {
	case isFloat && wf.BitsPerSample == 32:
		l.format = "f32le"
	case !isFloat && wf.BitsPerSample == 16:
		l.format = "s16le"
	case !isFloat && wf.BitsPerSample == 24:
		l.format = "s24le"
	case !isFloat && wf.BitsPerSample == 32:
		l.format = "s32le"
	default:
		return fmt.Errorf("%d bit sound", wf.BitsPerSample)
	}
	l.rate, l.channels, l.block = int(wf.SamplesPerSec), int(wf.Channels), int(wf.BlockAlign)
	if l.rate <= 0 || l.channels <= 0 || l.block <= 0 {
		return errors.New("odd sound format")
	}
	if hr := call(l.client, 3, 0 /* shared */, audclntStreamLoopback, bufferHns, 0, uintptr(unsafe.Pointer(wf)), 0); failed(hr) {
		return fmt.Errorf("loopback (%#x)", hr)
	}
	if hr := call(l.client, 14, uintptr(unsafe.Pointer(&iidIAudioCaptureClient)), uintptr(unsafe.Pointer(&l.capture))); failed(hr) {
		return fmt.Errorf("capture client (%#x)", hr)
	}
	return nil
}

// pump starts writing the sound to w (ffmpeg's stdin) until close.
func (l *loopback) pump(w io.Writer) {
	select {
	case l.start <- w:
	default:
	}
}

// capturing reads packets every 10 ms. Loopback sends nothing while nothing
// plays, so silence is written to keep the sound in step with the clock (and
// so with the picture).
func (l *loopback) capturing(w io.Writer) {
	if hr := call(l.client, 10); failed(hr) {
		return
	}
	defer call(l.client, 11)
	began := time.Now()
	var written int64 // frames
	zeros := make([]byte, l.rate/10*l.block)
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-l.quit:
			return
		case <-tick.C:
		}
		got := false
		for {
			var n uint32
			if hr := call(l.capture, 5, uintptr(unsafe.Pointer(&n))); failed(hr) || n == 0 {
				break
			}
			var data *byte
			var frames, flags uint32
			if hr := call(l.capture, 3, uintptr(unsafe.Pointer(&data)), uintptr(unsafe.Pointer(&frames)), uintptr(unsafe.Pointer(&flags)), 0, 0); failed(hr) {
				break
			}
			size := int(frames) * l.block
			var err error
			if flags&audclntBufferSilent != 0 || data == nil {
				err = writeZeros(w, zeros, size)
			} else {
				_, err = w.Write(unsafe.Slice(data, size))
			}
			call(l.capture, 4, uintptr(frames))
			if err != nil {
				return
			}
			written += int64(frames)
			got = true
		}
		if got {
			continue
		}
		// Nothing playing: catch up with silence once 50 ms behind.
		want := int64(time.Since(began).Seconds() * float64(l.rate))
		if behind := want - written; behind > int64(l.rate/20) {
			if err := writeZeros(w, zeros, int(behind)*l.block); err != nil {
				return
			}
			written += behind
		}
	}
}

func writeZeros(w io.Writer, zeros []byte, n int) error {
	for n > 0 {
		k := n
		if k > len(zeros) {
			k = len(zeros)
		}
		if _, err := w.Write(zeros[:k]); err != nil {
			return err
		}
		n -= k
	}
	return nil
}

func (l *loopback) close() {
	l.once.Do(func() { close(l.quit) })
}
