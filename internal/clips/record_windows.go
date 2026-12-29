//go:build windows

package clips

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/windows"

	"github.com/glow-moe/glow-collector/internal/applog"
	"github.com/glow-moe/glow-collector/internal/proc"
)

const exeSuffix = ".exe"

// Supported: Windows records (Desktop Duplication + WASAPI, audio_windows.go).
func Supported() bool { return true }

// DefaultDir is Videos\glow-live-clips (the member's own Videos folder,
// wherever they moved it).
func DefaultDir() string {
	videos := ""
	if p, err := windows.KnownFolderPath(windows.FOLDERID_Videos, 0); err == nil && p != "" {
		videos = p
	} else {
		home, _ := os.UserHomeDir()
		videos = filepath.Join(home, "Videos")
	}
	return defaultIn(videos)
}

const (
	createNoWindow = 0x08000000
	belowNormal    = 0x00004000
	normalPriority = 0x00000020
)

// hideWindow runs ffmpeg without a console and below normal priority, for the
// work that can wait: cutting, joining and sending clips. The game goes first
// (Sam 12-15).
func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow | belowNormal}
}

// hideRecorder is hideWindow for the recording itself, at normal priority.
// Below normal, a PC the game fills gave it almost no turns: a laptop's clips
// came out at a couple of frames a second (Sam 12-19). Not above normal: the
// game still isn't pushed aside.
func hideRecorder(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow | normalPriority}
}

// An encoder is the filter after the screen grab plus the codec arguments.
// GPU encoders take the captured frames straight from the GPU; the others
// copy them down first.
type encoder struct {
	name   string
	filter string // appended after ddagrab
	fps    int
	args   []string
	// ownSize: the frames never leave the GPU and this chain has no scaler,
	// so it's only for the screen's own size.
	ownSize bool
	// Set by withQuality: the most lines to record (0: all), and the filter
	// without its scaling, for a window that's scaled as it's grabbed.
	tall      int
	asGrabbed string
}

var encoders = []encoder{
	{name: "NVIDIA NVENC", fps: 60, args: []string{"-c:v", "h264_nvenc", "-preset", "p4", "-rc", "vbr", "-cq", "23", "-b:v", "15M", "-maxrate", "25M", "-g", "120", "-bf", "0"}},
	{name: "AMD AMF", fps: 60, args: []string{"-c:v", "h264_amf", "-usage", "transcoding", "-quality", "speed", "-rc", "vbr_peak", "-b:v", "15M", "-maxrate", "25M", "-g", "120", "-bf", "0"}},
	{name: "AMD AMF (copied)", filter: ",hwdownload,format=bgra", fps: 60, args: []string{"-c:v", "h264_amf", "-usage", "transcoding", "-quality", "speed", "-rc", "vbr_peak", "-b:v", "15M", "-maxrate", "25M", "-g", "120", "-bf", "0", "-pix_fmt", "nv12"}},
	// Intel without the trip through memory: the grab is handed to Quick Sync
	// on the GPU, which also turns it into the colors the encoder takes. PCs
	// whose screen hangs on another GPU can't do this and take the next one.
	{name: "Intel Quick Sync", filter: ",hwmap=derive_device=qsv,format=qsv,vpp_qsv=format=nv12", fps: 60, ownSize: true, args: []string{"-c:v", "h264_qsv", "-preset", "veryfast", "-b:v", "15M", "-maxrate", "25M", "-g", "120", "-bf", "0"}},
	{name: "Intel Quick Sync (copied)", filter: ",hwdownload,format=bgra", fps: 60, args: []string{"-c:v", "h264_qsv", "-preset", "veryfast", "-b:v", "15M", "-maxrate", "25M", "-g", "120", "-bf", "0", "-pix_fmt", "nv12"}},
	// No GPU encoder: 720p30 on the CPU, on at most 4 threads with the
	// superfast preset (measured 12-15 on a real clip: about a third less
	// than veryfast, and ultrafast looked too rough for little more).
	{name: cpuEncoder, filter: ",hwdownload,format=bgra,scale='trunc(min(1280,iw)/2)*2':-2:flags=fast_bilinear", fps: 30, args: []string{"-c:v", "libx264", "-preset", "superfast", "-crf", "24", "-g", "60", "-bf", "0", "-pix_fmt", "yuv420p", "-threads", "4"}},
}

// withQuality is e at the member's pick (Settings.Quality): "" keeps the
// game's own size at 60 FPS. A game smaller than the pick keeps its size. A
// window is made smaller by the GPU on its way in (grab); the whole screen on
// the CPU (the GPU's own scalers don't take that grab's frames on this ffmpeg,
// tried 12-15 on NVENC; it cost under 1% of an 8-thread PC). The CPU encoder
// stays at 720p30 whatever is picked.
func withQuality(e encoder, q string) encoder {
	h, fps := qualityOf(q)
	if e.name == cpuEncoder || (h == 0 && (fps == 0 || fps == e.fps)) {
		return e
	}
	out := e
	out.args = append([]string(nil), e.args...)
	if fps != 0 && fps != e.fps {
		out.fps = fps
		setArg(out.args, "-g", fmt.Sprint(2*fps)) // a keyframe every 2 seconds
	}
	if h > 0 {
		out.tall, out.asGrabbed = h, e.filter
		scale := fmt.Sprintf(",scale=-2:'min(ih,%d)':flags=fast_bilinear", h)
		if strings.Contains(e.filter, "hwdownload") {
			out.filter = e.filter + scale
		} else {
			out.filter = e.filter + ",hwdownload,format=bgra" + scale + ",format=nv12"
		}
	}
	return out
}

func setArg(args []string, name, value string) {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == name {
			args[i+1] = value
		}
	}
}

// maxWide is the widest picture every GPU's H.264 takes.
const maxWide = 4096

// sizeIn is what a window is recorded at: its own size, or smaller for the
// pick or a very wide screen. Even, as the encoders want.
func (e encoder) sizeIn(win proc.Window) (w, h int, smaller bool) {
	w, h = win.W, win.H
	if e.tall > 0 && h > e.tall {
		w, h, smaller = w*e.tall/h, e.tall, true
	}
	if w > maxWide {
		w, h, smaller = maxWide, h*maxWide/w, true
	}
	return w &^ 1, h &^ 1, smaller
}

// withRate gives a big or fast picture the bits it needs. 15 to 25 Mbit are
// for 1080p60; twice the pixels a second take about 1.7 times that.
func (e encoder) withRate(w, h int) encoder {
	if e.name == cpuEncoder || w <= 0 || h <= 0 {
		return e
	}
	more := math.Pow(float64(w)*float64(h)*float64(e.fps)/(1920*1080*60), 0.75)
	if more <= 1 {
		return e
	}
	e.args = append([]string(nil), e.args...)
	setArg(e.args, "-b:v", fmt.Sprintf("%.0fM", 15*more))
	setArg(e.args, "-maxrate", fmt.Sprintf("%.0fM", 25*more))
	return e
}

// grab is the picture going in: the game's window, or (win nil) the whole
// main screen. A window that changes size is fitted into the first one until
// the buffer follows (watchWindow).
//
// Twice the frames are asked for and half kept: Windows hands a window's
// frames out on the screen's own beat, so asking a 144 Hz screen for 60 a
// second gave 48 new ones (measured 12-29).
func (e encoder) grab(win *proc.Window) string {
	if win == nil {
		return fmt.Sprintf("ddagrab=output_idx=0:framerate=%d:draw_mouse=0%s[v]", e.fps, e.filter)
	}
	size, filter := "width=-2:height=-2", e.filter
	if e.tall > 0 {
		filter = e.asGrabbed
	}
	if w, h, smaller := e.sizeIn(*win); smaller {
		size = fmt.Sprintf("width=%d:height=%d:scale_mode=bicubic", w, h)
	}
	return fmt.Sprintf("gfxcapture=hwnd=%d:max_framerate=%d:capture_cursor=0:%s:resize_mode=scale_aspect,fps=%d%s[v]", win.HWND, 2*e.fps, size, e.fps, filter)
}

// tryOrder is the encoders to try at a pick, best first, prefer (what worked
// last time) before the others. A GPU that can't do 120 FPS does 60 before
// it's left to the CPU.
func tryOrder(prefer string, skip map[string]bool, quality string, win *proc.Window) []encoder {
	tall, fps := qualityOf(quality)
	picks := []string{quality}
	if fps > 60 {
		slower := ""
		if tall > 0 {
			slower = fmt.Sprintf("%dp60", tall)
		}
		picks = append(picks, slower)
	}
	var order []encoder
	for n, q := range picks {
		var at []encoder
		for _, e := range encoders {
			if skip[e.name] || (e.ownSize && tall > 0 && win == nil) || (e.name == cpuEncoder && n < len(picks)-1) {
				continue
			}
			e = withQuality(e, q)
			if win != nil {
				w, h, _ := e.sizeIn(*win)
				e = e.withRate(w, h)
			} else if e.tall > 0 {
				e = e.withRate(e.tall*16/9, e.tall)
			} else {
				e = e.withRate(1920, 1080)
			}
			if e.name == prefer {
				at = append([]encoder{e}, at...)
			} else {
				at = append(at, e)
			}
		}
		order = append(order, at...)
	}
	return order
}

// errQuiet: the try ended without a word why. A game that's still opening does
// that (Roblox, 12-29: NVENC was turned down once and the CPU kept the whole
// session), a driver that can't always says so.
var errQuiet = errors.New("ended without saying why")

// quietTries is how often an encoder is tried again after errQuiet.
const quietTries = 3

// probeAgain is probe with a second and a third chance after errQuiet. A
// window that's gone meanwhile is errStill: the game's next one is looked for.
func probeAgain(ff string, e encoder, win *proc.Window) error {
	return again(func() error { return probe(ff, e, win) }, func() bool {
		if win == nil {
			return true
		}
		_, open := proc.WindowNow(win.HWND)
		return open
	}, time.Second)
}

func again(try func() error, open func() bool, wait time.Duration) error {
	var err error
	for n := 1; ; n++ {
		if err = try(); err == nil {
			return nil
		}
		if !open() {
			return errStill
		}
		if !errors.Is(err, errQuiet) || n == quietTries {
			return err
		}
		time.Sleep(wait)
	}
}

// probe runs the encoder on a few real frames: the only sure way to know a
// driver takes it.
func probe(ff string, e encoder, win *proc.Window) error {
	args := []string{"-hide_banner", "-loglevel", "warning", "-filter_complex", e.grab(win), "-map", "[v]", "-frames:v", "8"}
	args = append(args, e.args...)
	args = append(args, "-f", "null", "-")
	cmd := exec.Command(ff, args...)
	hideWindow(cmd)
	done := make(chan error, 1)
	var out bytes.Buffer
	cmd.Stderr = &out
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			why := firstProblem(out.Bytes())
			if why == "" {
				return fmt.Errorf("%s: %w", e.name, errQuiet)
			}
			return fmt.Errorf("%s: %s", e.name, why)
		}
		return nil
	case <-time.After(8 * time.Second):
		_ = cmd.Process.Kill()
		if win != nil {
			return errStill
		}
		return fmt.Errorf("%s: timed out", e.name)
	}
}

// soundIn is how ffmpeg reads the mix from its stdin. Nothing but what the
// data is: ffmpeg 9.1, the build the app downloads, ends on the spot over an
// option it doesn't know here (-thread_queue_size did that to every recording
// with sound, 12-19; 9.0 took it).
func soundIn(format string, rate, channels int) []string {
	return []string{"-f", format, "-ar", fmt.Sprint(rate), "-ac", fmt.Sprint(channels), "-i", "pipe:0"}
}

var soundOut = []string{"-c:a", "aac", "-b:a", "160k", "-ac", "2"}

// probeSound sends a moment of silence the way the recording sends the mix.
func probeSound(ff, format string, rate, channels int) error {
	args := append([]string{"-hide_banner", "-loglevel", "error", "-nostats"}, soundIn(format, rate, channels)...)
	args = append(args, soundOut...)
	cmd := exec.Command(ff, append(args, "-f", "null", "-")...)
	hideWindow(cmd)
	cmd.Stdin = bytes.NewReader(make([]byte, rate/10*channels*4)) // 100 ms of f32le
	var out bytes.Buffer
	cmd.Stderr = &out
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			return errors.New(lastLines(out.Bytes(), 3))
		}
		return nil
	case <-time.After(8 * time.Second):
		_ = cmd.Process.Kill()
		return errors.New("timed out")
	}
}

// firstProblem is the line that says why, not the "nothing was written"
// ffmpeg ends on.
func firstProblem(b []byte) string {
	for _, l := range strings.Split(string(b), "\n") {
		low := strings.ToLower(l)
		if strings.Contains(low, "mfx session") || strings.Contains(low, "parsed_hwmap") || strings.Contains(low, "denied") || strings.Contains(low, "ddagrab") || strings.Contains(low, "gfxcapture") || strings.Contains(low, "cannot load") || strings.Contains(low, "no capable devices") || strings.Contains(low, "not supported") {
			return strings.TrimSpace(l)
		}
	}
	return lastLine(b)
}

type winRecorder struct {
	dir   string
	enc   string
	cmd   *exec.Cmd
	sound *sound

	mu   sync.Mutex
	dead bool
	err  string
	tail bytes.Buffer // ffmpeg's last words, for the error line
}

func (r *winRecorder) ringDir() string { return r.dir }
func (r *winRecorder) encoder() string { return r.enc }
func (r *winRecorder) audio() bool     { return r.sound != nil }
func (r *winRecorder) mic() bool       { return r.sound != nil && r.sound.hasMic }

func (r *winRecorder) alive() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return !r.dead
}

func (r *winRecorder) errText() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.err
}

// detail is the end of what ffmpeg said, for the log.
func (r *winRecorder) detail() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if s := lastLines(r.tail.Bytes(), 6); s != "" {
		return s
	}
	return r.err
}

func (r *winRecorder) stop() {
	r.mu.Lock()
	r.dead = true
	r.mu.Unlock()
	if r.sound != nil {
		r.sound.close()
	}
	if r.cmd != nil && r.cmd.Process != nil {
		_ = r.cmd.Process.Kill()
	}
	// The pieces are only a buffer; they go with it.
	go func(dir string) {
		time.Sleep(time.Second)
		_ = os.RemoveAll(dir)
	}(r.dir)
}

// tailWriter keeps the end of ffmpeg's error output.
type tailWriter struct{ r *winRecorder }

func (t tailWriter) Write(p []byte) (int, error) {
	t.r.mu.Lock()
	defer t.r.mu.Unlock()
	t.r.tail.Write(p)
	if t.r.tail.Len() > 4096 {
		b := t.r.tail.Bytes()
		keep := append([]byte(nil), b[len(b)-2048:]...)
		t.r.tail.Reset()
		t.r.tail.Write(keep)
	}
	return len(p), nil
}

// startRecorder starts the buffer with the first encoder that takes a few
// frames, prefer first. skip are the ones that crashed here (crashGuard).
func startRecorder(ff, prefer string, skip map[string]bool, pick soundPick, quality string, win *proc.Window) (recorder, error) {
	var enc *encoder
	var errs []string
	order := tryOrder(prefer, skip, quality, win)
	for i := range order {
		if err := probeAgain(ff, order[i], win); err != nil {
			if errors.Is(err, errStill) {
				return nil, err // no encoder gets a picture out of it
			}
			errs = append(errs, err.Error())
			continue
		}
		enc = &order[i]
		break
	}
	if enc == nil {
		all := strings.Join(errs, "; ")
		if strings.Contains(strings.ToLower(all), "access denied") {
			// The lock screen, a sign-in or UAC prompt: Windows keeps those out
			// of screen capture. It's tried again in a minute.
			return nil, errLocked
		}
		return nil, errors.New("This PC's screen couldn't be recorded (" + all + ")")
	}

	if len(errs) > 0 {
		applog.Printf("clips: %s at %d FPS it is; not taken here: %s", enc.name, enc.fps, strings.Join(errs, "; "))
	}

	// A buffer left by a run that didn't get to clean up (the app was killed,
	// the PC went off) is screen recording sitting in temp: it goes first.
	if old, _ := filepath.Glob(filepath.Join(os.TempDir(), "glow-clips-buffer-*")); len(old) > 0 {
		for _, d := range old {
			_ = os.RemoveAll(d)
		}
	}
	dir, err := os.MkdirTemp("", "glow-clips-buffer-")
	if err != nil {
		return nil, err
	}
	r := &winRecorder{dir: dir, enc: enc.name}

	// The game's sound (when on) and the mic (when picked); with neither, or
	// no device answering, the picture records anyway.
	var snd *sound
	if pick.game || pick.mic != "" {
		if snd, err = openSound(pick.game, pick.out, pick.mic); err != nil {
			snd = nil
		} else if err := probeSound(ff, snd.format, snd.rate, snd.channels); err != nil {
			// The picture is worth having without it; the log says why.
			applog.Printf("clips: ffmpeg doesn't take the sound: %v", err)
			snd.close()
			snd = nil
		}
	}

	args := []string{"-hide_banner", "-loglevel", "error", "-nostats"}
	if snd != nil {
		args = append(args, soundIn(snd.format, snd.rate, snd.channels)...)
	}
	args = append(args, "-filter_complex", enc.grab(win), "-map", "[v]")
	if snd != nil {
		args = append(args, "-map", "0:a")
	}
	args = append(args, enc.args...)
	if snd != nil {
		args = append(args, soundOut...)
	}
	args = append(args, "-f", "segment", "-segment_time", fmt.Sprint(segSeconds), "-segment_wrap", fmt.Sprint(segWrap),
		"-reset_timestamps", "1", "-segment_format", "mpegts", filepath.Join(dir, "ring%02d.ts"))

	cmd := exec.Command(ff, args...)
	hideRecorder(cmd)
	cmd.Stderr = tailWriter{r}
	var stdin io.WriteCloser
	if snd != nil {
		if stdin, err = cmd.StdinPipe(); err != nil {
			snd.close()
			return nil, err
		}
	}
	if err := cmd.Start(); err != nil {
		if snd != nil {
			snd.close()
		}
		_ = os.RemoveAll(dir)
		return nil, err
	}
	r.cmd = cmd
	tieToApp(cmd)
	if snd != nil {
		r.sound = snd
		go snd.pump(stdin)
	}
	go func() {
		err := cmd.Wait()
		r.mu.Lock()
		if !r.dead {
			r.dead = true
			r.err = "The recorder stopped: " + lastLine(r.tail.Bytes())
			if r.tail.Len() == 0 && err != nil {
				r.err = "The recorder stopped: " + err.Error()
			}
		}
		r.mu.Unlock()
		if snd != nil {
			snd.close()
		}
	}()
	return r, nil
}
