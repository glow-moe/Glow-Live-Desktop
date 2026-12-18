//go:build windows

package clips

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/glow-moe/glow-collector/internal/applog"
)

// Sound for the buffer: WASAPI, with raw COM calls so the app needs no audio
// library. The game's sound is loopback of an output (the default one, or the
// one the member picked); the mic, when picked, is a capture device. A mixer
// on the clock adds them up and hands ffmpeg one stereo float stream, so the
// sound stays in step with the picture whatever each device does.

var (
	ole32                = windows.NewLazySystemDLL("ole32.dll")
	procCoInitializeEx   = ole32.NewProc("CoInitializeEx")
	procCoUninitialize   = ole32.NewProc("CoUninitialize")
	procCoCreateInstance = ole32.NewProc("CoCreateInstance")
	procCoTaskMemFree    = ole32.NewProc("CoTaskMemFree")
	procPropVariantClear = ole32.NewProc("PropVariantClear")
)

var (
	clsidMMDeviceEnumerator = windows.GUID{Data1: 0xBCDE0395, Data2: 0xE52F, Data3: 0x467C, Data4: [8]byte{0x8E, 0x3D, 0xC4, 0x57, 0x92, 0x91, 0x69, 0x2E}}
	iidIMMDeviceEnumerator  = windows.GUID{Data1: 0xA95664D2, Data2: 0x9614, Data3: 0x4F35, Data4: [8]byte{0xA7, 0x46, 0xDE, 0x8D, 0xB6, 0x36, 0x17, 0xE6}}
	iidIAudioClient         = windows.GUID{Data1: 0x1CB9AD4C, Data2: 0xDBFA, Data3: 0x4C32, Data4: [8]byte{0xB1, 0x78, 0xC2, 0xF5, 0x68, 0xA7, 0x03, 0xB2}}
	iidIAudioCaptureClient  = windows.GUID{Data1: 0xC8ADBD64, Data2: 0xE71E, Data3: 0x48A0, Data4: [8]byte{0xA4, 0xDE, 0x18, 0x5C, 0x39, 0x5C, 0xD3, 0x17}}
	subtypeFloat            = windows.GUID{Data1: 0x00000003, Data2: 0x0000, Data3: 0x0010, Data4: [8]byte{0x80, 0x00, 0x00, 0xAA, 0x00, 0x38, 0x9B, 0x71}}
	pkeyFriendlyName        = propertyKey{fmtid: windows.GUID{Data1: 0xA45C254E, Data2: 0xDF1C, Data3: 0x4EFD, Data4: [8]byte{0x80, 0x20, 0x67, 0xD1, 0x46, 0xA8, 0x50, 0xE0}}, pid: 14}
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
	eRender               = 0
	eCapture              = 1
	deviceStateActive     = 1
	vtLPWSTR              = 31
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

type propertyKey struct {
	fmtid windows.GUID
	pid   uint32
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

// withCOM runs fn on a locked thread with COM up (multithreaded).
func withCOM(fn func() error) error {
	done := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		hr, _, _ := procCoInitializeEx.Call(0, 0)
		if failed(hr) && hr != rpcEChangedMode {
			done <- fmt.Errorf("CoInitializeEx %#x", hr)
			return
		}
		if hr == 0 || hr == sFalse {
			defer procCoUninitialize.Call()
		}
		done <- fn()
	}()
	return <-done
}

func newEnumerator() (*com, error) {
	var enum *com
	hr, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(&clsidMMDeviceEnumerator)), 0, clsctxAll,
		uintptr(unsafe.Pointer(&iidIMMDeviceEnumerator)), uintptr(unsafe.Pointer(&enum)))
	if failed(hr) {
		return nil, fmt.Errorf("no audio devices (%#x)", hr)
	}
	return enum, nil
}

func wstr(p *uint16) string {
	if p == nil {
		return ""
	}
	return windows.UTF16PtrToString(p)
}

func deviceID(dev *com) string {
	var p *uint16
	if hr := call(dev, 5, uintptr(unsafe.Pointer(&p))); failed(hr) || p == nil {
		return ""
	}
	defer procCoTaskMemFree.Call(uintptr(unsafe.Pointer(p)))
	return wstr(p)
}

func deviceName(dev *com) string {
	var store *com
	if hr := call(dev, 4, 0 /* STGM_READ */, uintptr(unsafe.Pointer(&store))); failed(hr) || store == nil {
		return ""
	}
	defer release(store)
	var pv [24]byte // PROPVARIANT: the type, then the value at 8
	if hr := call(store, 5, uintptr(unsafe.Pointer(&pkeyFriendlyName)), uintptr(unsafe.Pointer(&pv[0]))); failed(hr) {
		return ""
	}
	defer procPropVariantClear.Call(uintptr(unsafe.Pointer(&pv[0])))
	if binary.LittleEndian.Uint16(pv[0:2]) != vtLPWSTR {
		return ""
	}
	return wstr(*(**uint16)(unsafe.Pointer(&pv[8])))
}

// AudioDevices lists the sound outputs (whose sound can go in a clip) and the
// mics, the default of each marked.
func AudioDevices() (outs, mics []AudioDevice, err error) {
	err = withCOM(func() error {
		enum, err := newEnumerator()
		if err != nil {
			return err
		}
		defer release(enum)
		list := func(flow uintptr) []AudioDevice {
			def := ""
			var d *com
			if hr := call(enum, 4, flow, 0, uintptr(unsafe.Pointer(&d))); !failed(hr) && d != nil {
				def = deviceID(d)
				release(d)
			}
			var coll *com
			if hr := call(enum, 3, flow, deviceStateActive, uintptr(unsafe.Pointer(&coll))); failed(hr) || coll == nil {
				return nil
			}
			defer release(coll)
			var n uint32
			call(coll, 3, uintptr(unsafe.Pointer(&n)))
			var out []AudioDevice
			for i := uint32(0); i < n; i++ {
				var dev *com
				if hr := call(coll, 4, uintptr(i), uintptr(unsafe.Pointer(&dev))); failed(hr) || dev == nil {
					continue
				}
				id := deviceID(dev)
				out = append(out, AudioDevice{ID: id, Name: deviceName(dev), Default: id != "" && id == def})
				release(dev)
			}
			return out
		}
		outs, mics = list(eRender), list(eCapture)
		return nil
	})
	return outs, mics, err
}

// source is one WASAPI stream: loopback of an output, or a mic. Its thread
// keeps the newest second or two of it as stereo-or-mono float frames.
type source struct {
	rate, channels int
	isFloat        bool
	bits, block    int
	what           string // for the log

	mu  sync.Mutex
	buf []float32 // interleaved, at the device's rate and channels

	ready chan error
	quit  chan struct{}
	once  sync.Once
	wg    sync.WaitGroup

	client, capture *com // on the capture thread only
}

// openSource opens an output for loopback (mic false) or a mic, by id ("" =
// the default one).
func openSource(id string, mic bool) (*source, error) {
	s := &source{ready: make(chan error, 1), quit: make(chan struct{}), what: "the game's sound"}
	if mic {
		s.what = "the mic"
	}
	s.wg.Add(1)
	go s.thread(id, mic)
	if err := <-s.ready; err != nil {
		s.close()
		return nil, err
	}
	return s, nil
}

func (s *source) thread(id string, mic bool) {
	defer s.wg.Done()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	hr, _, _ := procCoInitializeEx.Call(0, 0)
	if failed(hr) && hr != rpcEChangedMode {
		s.ready <- fmt.Errorf("CoInitializeEx %#x", hr)
		return
	}
	if hr == 0 || hr == sFalse {
		defer procCoUninitialize.Call()
	}
	if err := s.setup(id, mic); err != nil {
		s.ready <- err
		return
	}
	defer release(s.capture)
	defer release(s.client)
	if hr := call(s.client, 10); failed(hr) {
		s.ready <- fmt.Errorf("start (%#x)", hr)
		return
	}
	defer call(s.client, 11)
	s.ready <- nil
	s.capturing()
}

func (s *source) setup(id string, mic bool) error {
	enum, err := newEnumerator()
	if err != nil {
		return err
	}
	defer release(enum)
	flow := uintptr(eRender)
	if mic {
		flow = eCapture
	}
	var dev *com
	if id != "" {
		p, err := windows.UTF16PtrFromString(id)
		if err != nil {
			return err
		}
		if hr := call(enum, 5, uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&dev))); failed(hr) || dev == nil {
			dev = nil // gone (unplugged): the default instead
		}
	}
	if dev == nil {
		if hr := call(enum, 4, flow, 0 /* eConsole */, uintptr(unsafe.Pointer(&dev))); failed(hr) {
			if mic {
				return fmt.Errorf("no mic (%#x)", hr)
			}
			return fmt.Errorf("no sound output (%#x)", hr)
		}
	}
	defer release(dev)
	if hr := call(dev, 3, uintptr(unsafe.Pointer(&iidIAudioClient)), clsctxAll, 0, uintptr(unsafe.Pointer(&s.client))); failed(hr) {
		return fmt.Errorf("audio client (%#x)", hr)
	}
	var wf *waveFormatEx
	if hr := call(s.client, 8, uintptr(unsafe.Pointer(&wf))); failed(hr) || wf == nil {
		return fmt.Errorf("mix format (%#x)", hr)
	}
	defer procCoTaskMemFree.Call(uintptr(unsafe.Pointer(wf)))
	s.isFloat = wf.FormatTag == waveFormatIEEEFloat
	if wf.FormatTag == waveFormatExtensible && wf.Size >= 22 {
		sub := (*windows.GUID)(unsafe.Add(unsafe.Pointer(wf), 24))
		s.isFloat = *sub == subtypeFloat
	} else if wf.FormatTag != waveFormatIEEEFloat && wf.FormatTag != waveFormatPCM {
		return fmt.Errorf("sound format %#x", wf.FormatTag)
	}
	s.bits = int(wf.BitsPerSample)
	if !(s.isFloat && s.bits == 32) && !(!s.isFloat && (s.bits == 16 || s.bits == 24 || s.bits == 32)) {
		return fmt.Errorf("%d bit sound", s.bits)
	}
	s.rate, s.channels, s.block = int(wf.SamplesPerSec), int(wf.Channels), int(wf.BlockAlign)
	if s.rate <= 0 || s.channels <= 0 || s.block <= 0 {
		return errors.New("odd sound format")
	}
	flags := uintptr(audclntStreamLoopback)
	if mic {
		flags = 0
	}
	if hr := call(s.client, 3, 0 /* shared */, flags, bufferHns, 0, uintptr(unsafe.Pointer(wf)), 0); failed(hr) {
		return fmt.Errorf("open (%#x)", hr)
	}
	if hr := call(s.client, 14, uintptr(unsafe.Pointer(&iidIAudioCaptureClient)), uintptr(unsafe.Pointer(&s.capture))); failed(hr) {
		return fmt.Errorf("capture client (%#x)", hr)
	}
	return nil
}

// sample reads one sample of the device's own format as -1..1.
func (s *source) sample(b []byte) float32 {
	switch {
	case s.isFloat:
		return math.Float32frombits(binary.LittleEndian.Uint32(b))
	case s.bits == 16:
		return float32(int16(binary.LittleEndian.Uint16(b))) / 32768
	case s.bits == 24:
		v := int32(uint32(b[0])<<8|uint32(b[1])<<16|uint32(b[2])<<24) >> 8
		return float32(v) / 8388608
	default:
		return float32(int32(binary.LittleEndian.Uint32(b))) / 2147483648
	}
}

// capturing reads packets every 10 ms into buf, keeping at most 2 seconds.
func (s *source) capturing() {
	keep := s.rate * s.channels * 2
	step := s.bits / 8
	told := false
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-s.quit:
			return
		case <-tick.C:
		}
		for {
			var n uint32
			if hr := call(s.capture, 5, uintptr(unsafe.Pointer(&n))); failed(hr) || n == 0 {
				break
			}
			var data *byte
			var frames, flags uint32
			if hr := call(s.capture, 3, uintptr(unsafe.Pointer(&data)), uintptr(unsafe.Pointer(&frames)), uintptr(unsafe.Pointer(&flags)), 0, 0); failed(hr) {
				break
			}
			count := int(frames) * s.channels
			got := make([]float32, count)
			if flags&audclntBufferSilent == 0 && data != nil {
				raw := unsafe.Slice(data, int(frames)*s.block)
				for f := 0; f < int(frames); f++ {
					for c := 0; c < s.channels; c++ {
						v := s.sample(raw[f*s.block+c*step:])
						if c, ok := cleanSample(v); !ok {
							v = c
							if !told {
								told = true
								applog.Printf("clips: %s sent a sound value that isn't a number, left out from here on", s.what)
							}
						}
						got[f*s.channels+c] = v
					}
				}
			}
			call(s.capture, 4, uintptr(frames))
			s.mu.Lock()
			s.buf = append(s.buf, got...)
			if len(s.buf) > keep {
				s.buf = s.buf[len(s.buf)-keep:]
			}
			s.mu.Unlock()
		}
	}
}

// take hands over up to n frames (fewer when it has less), as stereo.
func (s *source) take(n int) [][2]float32 {
	s.mu.Lock()
	have := len(s.buf) / s.channels
	if n > have {
		n = have
	}
	raw := s.buf[:n*s.channels]
	s.buf = s.buf[n*s.channels:]
	s.mu.Unlock()
	out := make([][2]float32, n)
	for i := 0; i < n; i++ {
		l := raw[i*s.channels]
		r := l
		if s.channels > 1 {
			r = raw[i*s.channels+1]
		}
		out[i] = [2]float32{l, r}
	}
	return out
}

func (s *source) backlog() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.buf) / s.channels
}

func (s *source) close() {
	s.once.Do(func() { close(s.quit) })
}

// sound is what the buffer records: the game and, if picked, the mic, mixed.
type sound struct {
	game, mic *source
	rate      int
	quit      chan struct{}
	once      sync.Once
	format    string
	channels  int
	hasMic    bool
}

// openSound opens the game's output (game on; out: a device id, "" =
// default) and the mic (mic: "" = none, "default", or a device id). Either may
// fail alone; with neither there's no sound.
func openSound(game bool, out, mic string) (*sound, error) {
	s := &sound{quit: make(chan struct{}), format: "f32le", channels: 2}
	var err error
	if game {
		if s.game, err = openSource(out, false); err != nil {
			s.game = nil
		}
	}
	if mic != "" {
		id := mic
		if id == "default" {
			id = ""
		}
		if m, merr := openSource(id, true); merr == nil {
			s.mic, s.hasMic = m, true
		}
	}
	switch {
	case s.game != nil:
		s.rate = s.game.rate
	case s.mic != nil:
		s.rate = 48000
	default:
		if err == nil {
			err = errors.New("no sound")
		}
		return nil, err
	}
	return s, nil
}

// pump writes the mix to w (ffmpeg's stdin) on the clock: every 10 ms the
// frames the clock says are due, the game's as they came, the mic's resampled
// to the game's rate; whatever a device hasn't sent is silence. A device that
// runs ahead is trimmed so neither drifts off the picture.
func (s *sound) pump(w io.Writer) {
	began := time.Now()
	var written int64
	var micRes resampler
	if s.mic != nil {
		micRes = resampler{from: s.mic.rate, to: s.rate}
	}
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	maxLag := s.rate / 5 // 200 ms
	out := make([]byte, 0, s.rate/10*8)
	for {
		select {
		case <-s.quit:
			return
		case <-tick.C:
		}
		due := int(int64(time.Since(began).Seconds()*float64(s.rate)) - written)
		if due <= 0 {
			continue
		}
		mix := make([][2]float32, due)
		if s.game != nil {
			if extra := s.game.backlog() - due - maxLag; extra > 0 {
				s.game.take(extra)
			}
			for i, f := range s.game.take(due) {
				mix[i] = f
			}
		}
		if s.mic != nil {
			need := micRes.need(due)
			if extra := s.mic.backlog() - need - s.mic.rate/5; extra > 0 {
				s.mic.take(extra)
			}
			for i, f := range micRes.run(s.mic.take(need), due) {
				mix[i][0] += f[0]
				mix[i][1] += f[1]
			}
		}
		out = out[:0]
		for _, f := range mix {
			for _, v := range f {
				v, _ = cleanSample(v)
				out = binary.LittleEndian.AppendUint32(out, math.Float32bits(v))
			}
		}
		if _, err := w.Write(out); err != nil {
			return
		}
		written += int64(due)
	}
}

func (s *sound) close() {
	s.once.Do(func() { close(s.quit) })
	if s.game != nil {
		s.game.close()
	}
	if s.mic != nil {
		s.mic.close()
	}
}
