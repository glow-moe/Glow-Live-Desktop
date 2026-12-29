package clips

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/glow-moe/glow-collector/internal/proc"
)

func TestWithQuality(t *testing.T) {
	nv, qsv, cpu := encoders[0], encoders[3], encoders[len(encoders)-1]
	if got := withQuality(nv, ""); got.filter != nv.filter || got.fps != 60 {
		t.Fatalf("best changed it: %+v", got)
	}
	got := withQuality(nv, "720p30")
	if got.fps != 30 || !strings.Contains(got.filter, "hwdownload,format=bgra,scale=-2:'min(ih,720)'") || !strings.HasSuffix(got.filter, ",format=nv12") {
		t.Fatalf("720p30 = %+v", got)
	}
	if strings.Join(got.args, " ") == strings.Join(nv.args, " ") || !strings.Contains(strings.Join(got.args, " "), "-g 60") {
		t.Fatalf("keyframes not every 2 s: %v", got.args)
	}
	if strings.Contains(strings.Join(nv.args, " "), "-g 60") {
		t.Fatal("the table itself changed")
	}
	if g := withQuality(qsv, "1080p60"); strings.Count(g.filter, "hwdownload") != 1 || !strings.Contains(g.filter, "min(ih,1080)") || g.fps != 60 {
		t.Fatalf("qsv = %+v", g)
	}
	if g := withQuality(cpu, "1080p60"); g.filter != cpu.filter || g.fps != 30 {
		t.Fatalf("the CPU encoder stays 720p30: %+v", g)
	}
	for _, q := range Qualities {
		if h, f := qualityOf(q); q != "" && h == 0 && f == 0 {
			t.Errorf("%q says nothing", q)
		}
	}
}

// The real grab at 720p30 (manual: needs a screen and NVENC).
func TestQualityLive(t *testing.T) {
	if os.Getenv("GLOW_CLIPS_LIVE") == "" {
		t.Skip("set GLOW_CLIPS_LIVE=1")
	}
	ff := FindFFmpeg()
	e := withQuality(encoders[0], "720p30")
	if err := probe(ff, e, nil); err != nil {
		t.Fatal(err)
	}
	out := t.TempDir() + "/q.mp4"
	args := append([]string{"-hide_banner", "-loglevel", "error", "-filter_complex", e.grab(nil), "-map", "[v]", "-frames:v", "30"}, e.args...)
	if b, err := exec.Command(ff, append(args, "-y", out)...).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, b)
	}
	b, _ := exec.Command("ffprobe", "-v", "error", "-select_streams", "v", "-show_entries", "stream=height,r_frame_rate", "-of", "csv=p=0", out).Output()
	t.Logf("%s", b)
	if !strings.HasPrefix(strings.TrimSpace(string(b)), "720,30/1") {
		t.Fatalf("got %s", b)
	}
}

func TestFreeBytes(t *testing.T) {
	if n := freeBytes(os.TempDir()); n <= 0 {
		t.Fatalf("temp drive free = %d", n)
	}
	if n := freeBytes(os.TempDir() + `\no\such\folder\yet`); n <= 0 {
		t.Fatalf("a folder not made yet asks its drive: %d", n)
	}
}

// A window is asked for twice the frames and thinned, before anything copies
// them off the GPU; the whole screen is asked for exactly what's kept.
func TestWindowGrab(t *testing.T) {
	g := encoders[2].grab(&proc.Window{HWND: 7})
	if !strings.Contains(g, "hwnd=7:max_framerate=120:") || !strings.Contains(g, ",fps=60,hwdownload") {
		t.Fatalf("60 FPS window: %s", g)
	}
	if g := withQuality(encoders[0], "720p30").grab(&proc.Window{HWND: 7}); !strings.Contains(g, "max_framerate=60:") || !strings.Contains(g, ",fps=30[v]") {
		t.Fatalf("30 FPS window: %s", g)
	}
	if g := encoders[0].grab(nil); !strings.HasPrefix(g, "ddagrab=") || strings.Contains(g, "gfxcapture") {
		t.Fatalf("whole screen: %s", g)
	}
}

func TestQualityPicks(t *testing.T) {
	for q, want := range map[string][2]int{"": {0, 0}, "120": {0, 120}, "30": {0, 30}, "2160p120": {2160, 120}, "1440p60": {1440, 60}, "720p30": {720, 30}, "999p60": {0, 0}, "60": {0, 0}} {
		if h, f := qualityOf(q); h != want[0] || f != want[1] {
			t.Errorf("%q = %d, %d", q, h, f)
		}
	}
	four := &proc.Window{HWND: 7, W: 3840, H: 2160}

	// Smaller on the GPU, without the trip through memory.
	g := withQuality(encoders[0], "1440p120").grab(four)
	if !strings.Contains(g, "width=2560:height=1440") || !strings.Contains(g, "max_framerate=240:") || !strings.Contains(g, "fps=120[v]") {
		t.Errorf("1440p120 of a 4K game: %s", g)
	}
	// Never bigger than the game.
	if g := withQuality(encoders[0], "2160p60").grab(&proc.Window{HWND: 7, W: 1920, H: 1009}); !strings.Contains(g, "width=-2:height=-2") {
		t.Errorf("made bigger: %s", g)
	}
	// A 5120 wide screen fits what every GPU takes.
	if w, h, _ := encoders[0].sizeIn(proc.Window{W: 5120, H: 1440}); w != 4096 || h != 1152 {
		t.Errorf("ultrawide: %dx%d", w, h)
	}

	order := tryOrder("AMD AMF", nil, "2160p120", four)
	if order[0].name != "AMD AMF" || order[0].fps != 120 || order[len(order)-1].name != cpuEncoder {
		t.Fatalf("order: %+v", order)
	}
	var at60, cpus int
	for _, e := range order {
		if e.fps == 60 {
			at60++
		}
		if e.name == cpuEncoder {
			cpus++
		}
	}
	if at60 != len(encoders)-1 || cpus != 1 {
		t.Errorf("%d tries at 60, %d on the CPU", at60, cpus)
	}
	if a := strings.Join(order[0].args, " "); !strings.Contains(a, "-b:v 71M") || !strings.Contains(a, "-maxrate 119M") || !strings.Contains(a, "-g 240") {
		t.Errorf("4K120 bits: %s", a)
	}
	if a := strings.Join(tryOrder("", nil, "", &proc.Window{W: 1920, H: 1080})[0].args, " "); a != strings.Join(encoders[0].args, " ") {
		t.Errorf("1080p60 changed: %s", a)
	}
}
