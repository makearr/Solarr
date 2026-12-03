package procstat

import (
	"strconv"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

func write(t *testing.T, fsys *fsx.Mem, path, text string) {
	t.Helper()
	w, err := fsys.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte(text)); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestRatesBetweenTwoReadings(t *testing.T) {
	fake := clock.NewFakeAtEpoch()
	fsys := fsx.NewMem(fake)
	if err := fsys.MkdirAll("/proc/self", 0o755); err != nil {
		t.Fatal(err)
	}
	set := func(utime, stime, read, written int) {
		write(t, fsys, "/proc/self/stat", "42 (sol arr) S 1 1 1 0 -1 0 0 0 0 0 "+strconv.Itoa(utime)+" "+strconv.Itoa(stime)+" 0 0 20 0 1 0 0 0 0\n")
		write(t, fsys, "/proc/self/statm", "100 25 10 1 0 5 0\n")
		write(t, fsys, "/proc/self/io", "rchar: "+strconv.Itoa(read)+"\nwchar: "+strconv.Itoa(written)+"\nread_bytes: 0\nwrite_bytes: 0\n")
	}
	sampler := New(fsys, fake)
	set(100, 50, 1000, 0)
	if _, ok := sampler.Rates(); ok {
		t.Fatal("first reading has nothing to compare with")
	}
	fake.Advance(time.Minute)
	set(400, 200, 7000, 600)
	rates, ok := sampler.Rates()
	if !ok {
		t.Fatal("no rates")
	}
	if rates.CPUPercent != 7.5 || rates.ResidentBytes != 25*4096 || rates.ReadBytesPerSec != 100 || rates.WriteBytesPerSec != 10 {
		t.Fatalf("rates = %+v", rates)
	}
}

func TestChildrenRatesCountOnlyDescendantsAndTheirGPUTime(t *testing.T) {
	fake := clock.NewFakeAtEpoch()
	fsys := fsx.NewMem(fake)
	for _, dir := range []string{"/proc/10", "/proc/11", "/proc/12", "/proc/20", "/proc/11/fdinfo"} {
		if err := fsys.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// 10 is this process, 11 its child, 12 the child's child, 20 someone else's.
	stat := func(pid, ppid int) string { return strconv.Itoa(pid) + " (x) S " + strconv.Itoa(ppid) + " 1 1 0 -1\n" }
	write(t, fsys, "/proc/10/stat", stat(10, 1))
	write(t, fsys, "/proc/11/stat", stat(11, 10))
	write(t, fsys, "/proc/12/stat", stat(12, 11))
	write(t, fsys, "/proc/20/stat", stat(20, 1))
	set := func(read, written, busy int) {
		write(t, fsys, "/proc/11/io", "rchar: "+strconv.Itoa(read)+"\nwchar: "+strconv.Itoa(written)+"\n")
		write(t, fsys, "/proc/12/io", "rchar: "+strconv.Itoa(read)+"\nwchar: 0\n")
		write(t, fsys, "/proc/20/io", "rchar: 999999\nwchar: 999999\n")
		write(t, fsys, "/proc/11/fdinfo/5", "drm-driver:\ti915\ndrm-client-id:\t7\ndrm-engine-video:\t"+strconv.Itoa(busy)+" ns\n")
		write(t, fsys, "/proc/11/fdinfo/6", "drm-driver:\ti915\ndrm-client-id:\t7\ndrm-engine-video:\t"+strconv.Itoa(busy)+" ns\n")
	}
	children := &Children{fsys: fsys, clock: fake, self: 10, io: map[int]childCounters{}, engines: map[string]int64{}}
	set(1000, 500, 0)
	if _, ok := children.Rates(t.Context()); ok {
		t.Fatal("the first sample has nothing to compare with")
	}
	fake.Advance(10 * time.Second)
	set(11000, 2500, 5_000_000_000)
	rates, ok := children.Rates(t.Context())
	if !ok {
		t.Fatal("no rates")
	}
	if rates.ReadBytesPerSec != 2000 || rates.WriteBytesPerSec != 200 {
		t.Errorf("io = %v read, %v written per second; want 2000 and 200 (child and grandchild, not the stranger)", rates.ReadBytesPerSec, rates.WriteBytesPerSec)
	}
	if rates.GPUPercent["video"] != 50 {
		t.Errorf("gpu = %v, want the video engine half busy, its client counted once", rates.GPUPercent)
	}
}

func TestParseNvidiaPmonSumsOnlyTheListedProcesses(t *testing.T) {
	output := "# gpu        pid  type    sm   mem   enc   dec   jpg   ofa   command\n# Idx          #   C/G     %     %     %     %     %     %   name\n    0      11     C    30     5    12     -     -     -   ffmpeg\n    0      99     G    80    10     -     -     -     -   other\n"
	got := ParseNvidiaPmon(output, []int{11})
	if got["sm"] != 30 || got["enc"] != 12 || got["dec"] != 0 {
		t.Errorf("got %v, want sm 30 enc 12 for pid 11 only", got)
	}
}

func TestChildrenPollKeepsARunThatEndsBeforeTheNextMinuteSample(t *testing.T) {
	fake := clock.NewFakeAtEpoch()
	fsys := fsx.NewMem(fake)
	for _, dir := range []string{"/proc/10", "/proc/11", "/proc/11/fdinfo"} {
		if err := fsys.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write(t, fsys, "/proc/10/stat", "10 (x) S 1 1 1 0 -1\n")
	children := &Children{fsys: fsys, clock: fake, self: 10, io: map[int]childCounters{}, engines: map[string]int64{}}
	children.Rates(t.Context())
	// A three second encode: the child appears, works, and is gone before the minute is out.
	fake.Advance(10 * time.Second)
	write(t, fsys, "/proc/11/stat", "11 (ffmpeg) S 10 1 1 0 -1\n")
	write(t, fsys, "/proc/11/io", "rchar: 6000\nwchar: 1200\n")
	write(t, fsys, "/proc/11/fdinfo/5", "drm-client-id:\t7\ndrm-engine-video:\t3000000000 ns\n")
	children.Poll(t.Context())
	fake.Advance(2 * time.Second)
	write(t, fsys, "/proc/11/io", "rchar: 12000\nwchar: 2400\n")
	write(t, fsys, "/proc/11/fdinfo/5", "drm-client-id:\t7\ndrm-engine-video:\t6000000000 ns\n")
	children.Poll(t.Context())
	for _, name := range []string{"/proc/11/stat", "/proc/11/io", "/proc/11/fdinfo/5"} {
		if err := fsys.Remove(name); err != nil {
			t.Fatal(err)
		}
	}
	fake.Advance(48 * time.Second)
	rates, ok := children.Rates(t.Context())
	if !ok {
		t.Fatal("no rates")
	}
	if rates.ReadBytesPerSec != 200 || rates.WriteBytesPerSec != 40 || rates.GPUPercent["video"] != 10 {
		t.Errorf("rates = %+v; want 200 read and 40 written a second and the video engine a tenth busy over the minute", rates)
	}
}

func TestChildrenRatesReadXeCyclesAsAShareOfTheClassTotal(t *testing.T) {
	fake := clock.NewFakeAtEpoch()
	fsys := fsx.NewMem(fake)
	for _, dir := range []string{"/proc/10", "/proc/11", "/proc/11/fdinfo"} {
		if err := fsys.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write(t, fsys, "/proc/10/stat", "10 (x) S 1 1 1 0 -1\n")
	write(t, fsys, "/proc/11/stat", "11 (ffmpeg) S 10 1 1 0 -1\n")
	write(t, fsys, "/proc/11/io", "rchar: 0\nwchar: 0\n")
	set := func(busy, total int) {
		write(t, fsys, "/proc/11/fdinfo/5", "drm-driver:\txe\ndrm-client-id:\t7\ndrm-cycles-vcs:\t"+strconv.Itoa(busy)+"\ndrm-total-cycles-vcs:\t"+strconv.Itoa(total)+"\ndrm-engine-capacity-vcs:\t2\n")
	}
	children := &Children{fsys: fsys, clock: fake, self: 10, io: map[int]childCounters{}, engines: map[string]int64{}}
	set(1000, 4000)
	children.Rates(t.Context())
	fake.Advance(10 * time.Second)
	set(1300, 5200)
	rates, ok := children.Rates(t.Context())
	if !ok {
		t.Fatal("no rates")
	}
	if want := map[string]float64{"vcs": 25}; len(rates.GPUPercent) != 1 || rates.GPUPercent["vcs"] != want["vcs"] {
		t.Errorf("gpu = %v, want %v (300 busy of 1200 elapsed cycles)", rates.GPUPercent, want)
	}
}

func TestChildrenRatesShowAnIdleGPUAsZero(t *testing.T) {
	fake := clock.NewFakeAtEpoch()
	fsys := fsx.NewMem(fake)
	for _, dir := range []string{"/proc/10", "/dev/dri"} {
		if err := fsys.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write(t, fsys, "/proc/10/stat", "10 (x) S 1 1 1 0 -1\n")
	write(t, fsys, "/dev/dri/renderD128", "")
	children := &Children{fsys: fsys, clock: fake, self: 10, io: map[int]childCounters{}, engines: map[string]int64{}}
	children.Rates(t.Context())
	fake.Advance(time.Minute)
	rates, _ := children.Rates(t.Context())
	if len(rates.GPUPercent) != 1 || rates.GPUPercent[IdleGPUScope] != 0 {
		t.Errorf("gpu = %v, want only %q at 0", rates.GPUPercent, IdleGPUScope)
	}
	if err := fsys.Remove("/dev/dri/renderD128"); err != nil {
		t.Fatal(err)
	}
	write(t, fsys, "/dev/dri/card0", "")
	fake.Advance(time.Minute)
	if rates, _ = children.Rates(t.Context()); len(rates.GPUPercent) != 0 {
		t.Errorf("gpu = %v, want none without a render device (a card node alone does not count)", rates.GPUPercent)
	}
}
