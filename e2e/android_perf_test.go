package e2e

import (
	"fmt"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestAndroidPerf measures the release build, as users run it, against the standard in docs/android-performance.md:
// what a page costs while nothing happens on it, in the background, scrolling a long conversation, in memory and to
// start. It asserts what holds on any phone (frames drawn when nothing moves, the rate of a page's loops, memory
// coming back) and budgets in time that an emulator on a laptop meets with room to spare; the times themselves are
// in the log, to set against a real phone's.
func TestAndroidPerf(t *testing.T) {
	if testing.Short() {
		t.Skip("e2e")
	}
	if os.Getenv("HERMESH_ANDROID_E2E") == "" {
		t.Skip("set HERMESH_ANDROID_E2E=1 to run the Android app's end-to-end tests")
	}
	d, control := androidSetup(t, "benchmark")
	var report []string
	t.Cleanup(func() { t.Logf("Android performance:\n  %s", strings.Join(report, "\n  ")) })
	note := func(format string, args ...any) { report = append(report, fmt.Sprintf(format, args...)) }

	t.Run("starts cold within a second", func(t *testing.T) {
		d.wait(t, 60*time.Second, "the first page", byID("scan-computer"))
		var times []int
		for range 3 {
			times = append(times, d.coldStart(t))
			d.wait(t, 30*time.Second, "the first page", byID("scan-computer"))
		}
		sort.Ints(times)
		note("cold start to the first page: %d ms (median of %v)", times[1], times)
		if times[1] > 1000 {
			t.Errorf("cold start took %d ms, over 1000", times[1])
		}
	})

	t.Run("the sample workspace stops the first page under it", func(t *testing.T) {
		d.tap(t, byID("try-demo"))
		d.wait(t, 10*time.Second, "the sample workspace", byID("exit-demo"))
		d.openOverview(t)
		time.Sleep(2 * time.Second) // it has risen, and the page under it has stopped
		fps, cpu := d.load(t, 3*time.Second)
		note("sample overview: %.1f frames/s, %.0f ms/s of CPU", fps, cpu)
		if fps > 0 {
			d.fail(t, fmt.Sprintf("stillness: the sample overview drew %.1f frames a second", fps))
		}
		d.tap(t, byID("exit-demo"))
		d.wait(t, 10*time.Second, "the first page", byID("scan-computer"))
	})

	if !t.Run("joins the owner by its invite", func(t *testing.T) { d.join(t, control) }) {
		t.FailNow()
	}

	t.Run("an overview with a task at work is drawn at most 30 times a second", func(t *testing.T) {
		d.openOverview(t)
		time.Sleep(3 * time.Second) // what the overview loads has come
		d.wait(t, 10*time.Second, "the task at work", byText("跑很久"))
		fps, cpu := d.load(t, 3*time.Second)
		note("overview, a task at work (its bar and the map's comets, 30 a second): %.1f frames/s, %.0f ms/s of CPU", fps, cpu)
		if fps > 32 {
			d.fail(t, fmt.Sprintf("at most 30 frames a second: the overview drew %.1f", fps))
		}
	})

	t.Run("opening Settings, a page in it and a menu keeps every frame of the move", func(t *testing.T) {
		checkMoves(t, d.moves(t, 5), note)
	})

	t.Run("Her, idle, is drawn at most 16 times a second", func(t *testing.T) {
		d.tap(t, byID("menu"))
		d.tap(t, byID("her-place"))
		time.Sleep(3 * time.Second) // her hello is over
		fps, cpu := d.load(t, 5*time.Second)
		note("Her, idle (her breathing, 15 a second; her blink, 30): %.1f frames/s, %.0f ms/s of CPU", fps, cpu)
		if fps > 18 {
			t.Errorf("Her's page, idle, drew %.1f frames a second, over 18", fps)
		}
	})

	t.Run("in the background, draws nothing", func(t *testing.T) {
		d.adb("shell", "input", "keyevent", "KEYCODE_HOME")
		time.Sleep(2 * time.Second)
		fps, cpu := d.load(t, 5*time.Second)
		note("in the background: %.1f frames/s, %.0f ms/s of CPU", fps, cpu)
		if fps > 0 || cpu > 10 {
			t.Errorf("in the background, it drew %.1f frames a second and used %.0f ms of CPU a second", fps, cpu)
		}
		d.adb("shell", "am", "start", "-n", androidPackage+"/.MainActivity")
		d.wait(t, 10*time.Second, "the app in front", byID("menu"))
	})

	for _, kind := range []string{"long", "rich"} {
		controlCall(t, control, "POST", kind+"?title="+url.QueryEscape("perf-"+kind), nil)
	}
	t.Run("a long conversation scrolls within the frame", func(t *testing.T) {
		d.openSession(t, "perf-long")
		time.Sleep(3 * time.Second)
		fps, cpu := d.load(t, 3*time.Second)
		note("a finished conversation, at rest: %.1f frames/s, %.0f ms/s of CPU", fps, cpu)
		if fps > 0 {
			d.fail(t, fmt.Sprintf("stillness: the finished conversation drew %.1f frames a second", fps))
		}
		f := d.scroll(t, 12)
		note("scrolling a long conversation: %d frames, p50 %.1f ms, p90 %.1f ms, p99 %.1f ms, %d over 16.7 ms", f.n, f.p50, f.p90, f.p99, f.slow)
		if f.n < 20 {
			t.Fatalf("scrolling drew only %d frames", f.n)
		}
		if f.p90 > 16.7 || float64(f.slow) > 0.05*float64(f.n) {
			t.Errorf("scrolling: p90 %.1f ms, %d of %d frames over 16.7 ms", f.p90, f.slow, f.n)
		}
	})

	t.Run("memory comes back after opening conversations", func(t *testing.T) {
		visit := func() {
			for _, kind := range []string{"long", "rich"} {
				d.openSession(t, "perf-"+kind)
				d.scroll(t, 4)
			}
			d.openOverview(t)
			time.Sleep(3 * time.Second)
		}
		visit()
		first := d.pss(t)
		for range 5 {
			visit()
		}
		last := d.pss(t)
		note("memory (PSS) on the overview after opening two conversations once: %d MB; six times: %d MB", first, last)
		if last > first+25 {
			t.Errorf("memory grew from %d MB to %d MB over five more visits", first, last)
		}
		if last > 250 {
			t.Errorf("memory is %d MB, over 250", last)
		}
	})
}

// openOverview opens the overview from the menu.
func (d androidEmulator) openOverview(t *testing.T) {
	t.Helper()
	d.tap(t, byID("menu"))
	d.tap(t, byID("overview-place"))
	d.gone(t, 10*time.Second, "the menu", byID("drawer"))
}

// pid is the app's process.
func (d androidEmulator) pid(t *testing.T) string {
	t.Helper()
	p := strings.TrimSpace(d.adb("shell", "pidof", androidPackage))
	if p == "" {
		t.Fatal("the app is not running")
	}
	return p
}

// cpuMillis is the CPU time the app's process has used, in milliseconds (its ticks are hundredths of a second).
func (d androidEmulator) cpuMillis(t *testing.T, pid string) float64 {
	t.Helper()
	stat := d.adb("shell", "cat", "/proc/"+pid+"/stat")
	f := strings.Fields(stat[strings.LastIndex(stat, ")")+1:]) // after the name, which may hold spaces
	if len(f) < 13 {
		t.Fatalf("read the app's CPU time: %q", stat)
	}
	user, _ := strconv.ParseFloat(f[11], 64)
	system, _ := strconv.ParseFloat(f[12], 64)
	return (user + system) * 10
}

var framesRendered = regexp.MustCompile(`Total frames rendered: (\d+)`)

// load is what the app costs over window, as it stands: frames drawn a second, and milliseconds of CPU a second.
func (d androidEmulator) load(t *testing.T, window time.Duration) (fps, cpu float64) {
	t.Helper()
	pid := d.pid(t)
	d.adb("shell", "dumpsys", "gfxinfo", androidPackage, "reset")
	c0 := d.cpuMillis(t, pid)
	time.Sleep(window)
	c1 := d.cpuMillis(t, pid)
	m := framesRendered.FindStringSubmatch(d.adb("shell", "dumpsys", "gfxinfo", androidPackage))
	if m == nil {
		t.Fatal("read the frames drawn")
	}
	n, _ := strconv.Atoi(m[1])
	return float64(n) / window.Seconds(), (c1 - c0) / window.Seconds()
}

var totalPSS = regexp.MustCompile(`TOTAL PSS:\s+(\d+)`)

// pss is the app's memory, in megabytes, as it counts against the phone's (proportional set size).
func (d androidEmulator) pss(t *testing.T) int {
	t.Helper()
	m := totalPSS.FindStringSubmatch(d.adb("shell", "dumpsys", "meminfo", androidPackage))
	if m == nil {
		t.Fatal("read the app's memory")
	}
	kb, _ := strconv.Atoi(m[1])
	return kb / 1024
}

var totalTime = regexp.MustCompile(`TotalTime: (\d+)`)

// coldStart stops the app and starts it again, and returns the time to its first frame, in milliseconds.
func (d androidEmulator) coldStart(t *testing.T) int {
	t.Helper()
	d.adb("shell", "am", "force-stop", androidPackage)
	time.Sleep(time.Second)
	m := totalTime.FindStringSubmatch(d.adb("shell", "am", "start", "-W", "-n", androidPackage+"/.MainActivity"))
	if m == nil {
		t.Fatal("start the app")
	}
	ms, _ := strconv.Atoi(m[1])
	return ms
}

type frameTimes struct {
	n, slow       int
	p50, p90, p99 float64
}

// scroll flings the page up and down swipes times and returns how long its frames took, from the display's signal to
// the frame done.
func (d androidEmulator) scroll(t *testing.T, swipes int) frameTimes {
	t.Helper()
	w, h := 1080, 2400
	if m := regexp.MustCompile(`(\d+)x(\d+)`).FindStringSubmatch(d.adb("shell", "wm", "size")); m != nil {
		w, _ = strconv.Atoi(m[1])
		h, _ = strconv.Atoi(m[2])
	}
	x, top, bottom := strconv.Itoa(w/2), strconv.Itoa(h*3/10), strconv.Itoa(h*7/10)
	d.adb("shell", "dumpsys", "gfxinfo", androidPackage, "reset")
	for i := range swipes {
		from, to := top, bottom // back towards the start: the conversation opens at its end
		if i%4 >= 2 {
			from, to = bottom, top
		}
		d.adb("shell", "input", "swipe", x, from, x, to, "120")
		time.Sleep(900 * time.Millisecond)
	}
	var head []string
	var ms []float64
	for _, l := range strings.Split(d.adb("shell", "dumpsys", "gfxinfo", androidPackage, "framestats"), "\n") {
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, "Flags,") {
			head = strings.Split(l, ",")
			continue
		}
		f := strings.Split(l, ",")
		if head == nil || len(f) < len(head) || f[0] != "0" { // a frame drawn as usual, not the first of a window or a resize
			continue
		}
		at := func(name string) float64 {
			for i, h := range head {
				if h == name {
					v, _ := strconv.ParseFloat(f[i], 64)
					return v
				}
			}
			return 0
		}
		ms = append(ms, (at("FrameCompleted")-at("IntendedVsync"))/1e6)
	}
	sort.Float64s(ms)
	var r frameTimes
	r.n = len(ms)
	if r.n == 0 {
		return r
	}
	pct := func(p float64) float64 { return ms[min(r.n-1, int(float64(r.n)*p))] }
	r.p50, r.p90, r.p99 = pct(0.5), pct(0.9), pct(0.99)
	for _, v := range ms {
		if v > 16.7 {
			r.slow++
		}
	}
	return r
}

var motionLine = regexp.MustCompile(`HermeshMotion: (\S+) waited=(\d+) frames=(\d+) longest=(\d+) at=(\d+) step=([\d.]+)`)

// motion is one move the app timed (MotionProbe in apps/android/.../ui/Motion.kt): how long it waited to start, the
// longest time between two of its frames, and its largest step in one frame, as a share of the way.
type motion struct {
	waited, longest int
	step            float64
}

// moves opens the account menu, Settings from it, a page in Settings and back, and closes Settings, times times, each
// the first time since the app started (as it is after a phone has put it away: the slowest), and returns the moves
// the app timed, by name: menu, sheet, push and pop.
func (d androidEmulator) moves(t *testing.T, times int) map[string][]motion {
	t.Helper()
	d.adb("logcat", "-c")
	for range times {
		d.coldStart(t)
		d.tap(t, byID("menu"))
		time.Sleep(time.Second) // the side menu is drawn under the page: it is in place once the page has moved aside
		d.tap(t, byID("account"))
		d.tap(t, byExactText("Settings")) // the menu's own window has no ids
		time.Sleep(1500 * time.Millisecond)
		d.tap(t, byID("account-card"))
		time.Sleep(1200 * time.Millisecond)
		d.tap(t, byID("back"))
		time.Sleep(time.Second)
		d.tap(t, byID("close"))
		d.gone(t, 10*time.Second, "Settings", byID("account-card"))
	}
	// Back as it was: the side menu put away.
	if _, ok := d.find(byID("menu")); !ok {
		d.tap(t, byID("drawer-dim"))
		d.wait(t, 10*time.Second, "the page", byID("menu"))
	}
	got := map[string][]motion{}
	for _, l := range strings.Split(d.adb("logcat", "-d", "-s", "HermeshMotion:I"), "\n") {
		if m := motionLine.FindStringSubmatch(l); m != nil {
			waited, _ := strconv.Atoi(m[2])
			longest, _ := strconv.Atoi(m[4])
			step, _ := strconv.ParseFloat(m[6], 64)
			got[m[1]] = append(got[m[1]], motion{waited, longest, step})
		}
	}
	return got
}

// checkMoves holds each move to the standard in docs/android-performance.md: no more than one frame missed between
// two of its frames (34 ms), and no step of more than a quarter of the way, in the median of its times.
func checkMoves(t *testing.T, got map[string][]motion, note func(string, ...any)) {
	t.Helper()
	for _, name := range []string{"menu", "sheet", "push", "pop"} {
		ms := got[name]
		if len(ms) == 0 {
			t.Errorf("no %s move was timed", name)
			continue
		}
		med := func(f func(motion) float64) float64 {
			v := make([]float64, len(ms))
			for i, m := range ms {
				v[i] = f(m)
			}
			sort.Float64s(v)
			return v[len(v)/2]
		}
		waited := med(func(m motion) float64 { return float64(m.waited) })
		longest := med(func(m motion) float64 { return float64(m.longest) })
		step := med(func(m motion) float64 { return m.step })
		note("%s: starts after %.0f ms, longest between frames %.0f ms, largest step %.2f of the way (medians of %d)", name, waited, longest, step, len(ms))
		if longest > 34 || step > 0.25 {
			t.Errorf("%s: %.0f ms between two of its frames, a step of %.2f of the way: over 34 ms or 0.25 (%+v)", name, longest, step, ms)
		}
	}
}
