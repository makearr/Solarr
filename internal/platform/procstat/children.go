package procstat

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

// ChildRates is what Solarr's own child processes (the ffmpeg runs) did between two samples.
type ChildRates struct {
	// ReadBytesPerSec and WriteBytesPerSec count the children's read(2) and write(2) traffic.
	ReadBytesPerSec, WriteBytesPerSec float64
	// GPUPercent is each GPU engine's busy share, of one engine, summed over the children using it; empty without a GPU in use.
	GPUPercent map[string]float64
}

type childCounters struct {
	read, written int64
}

// Children samples the descendants of this process: their IO from /proc/<pid>/io and their GPU engine time from the
// drm lines of /proc/<pid>/fdinfo (Intel and AMD), the NVIDIA tool's per-process table where it is installed.
type Children struct {
	fsys  fsx.FS
	clock clock.Clock
	self  int
	io    map[int]childCounters
	// engines are cumulative busy nanoseconds by process, drm client and engine, as the last poll saw them.
	engines map[string]int64
	// at is when Rates last answered; the accumulators hold what the polls since found.
	at                time.Time
	polled            bool
	readAcc, writeAcc int64
	engineAcc         map[string]int64
	nvidiaPeak        map[string]float64
	nvidia            string
}

// NewChildren builds a sampler of the children of this process.
func NewChildren(fsys fsx.FS, c clock.Clock) *Children {
	tool, _ := exec.LookPath("nvidia-smi")
	return &Children{fsys: fsys, clock: c, self: os.Getpid(), io: map[int]childCounters{}, engines: map[string]int64{}, nvidia: tool}
}

// Poll reads the children's counters once and adds what they did since the last poll to the running totals, so a run
// that starts and ends between two Rates calls still counts; the first poll is only a baseline.
func (c *Children) Poll(ctx context.Context) {
	pids, ok := c.descendants()
	if !ok {
		return
	}
	io := map[int]childCounters{}
	engines := map[string]int64{}
	for _, pid := range pids {
		counters := c.readIO(pid)
		io[pid] = counters
		before := c.io[pid]
		if c.polled {
			c.readAcc += max(0, counters.read-before.read)
			c.writeAcc += max(0, counters.written-before.written)
		}
		for key, nanoseconds := range c.readEngines(pid) {
			engines[key] = nanoseconds
			if c.polled {
				_, engine, _ := strings.Cut(key, "|")
				_, engine, _ = strings.Cut(engine, "|")
				if c.engineAcc == nil {
					c.engineAcc = map[string]int64{}
				}
				c.engineAcc[engine] += max(0, nanoseconds-c.engines[key])
			}
		}
	}
	c.io, c.engines, c.polled = io, engines, true
	if len(pids) > 0 && c.nvidia != "" {
		for engine, percent := range c.nvidiaPercent(ctx, pids) {
			if c.nvidiaPeak == nil {
				c.nvidiaPeak = map[string]float64{}
			}
			c.nvidiaPeak["nvidia "+engine] = max(c.nvidiaPeak["nvidia "+engine], percent)
		}
	}
}

// Rates answers what the children did, averaged over the time since the previous call (the figures Poll collected in
// between included); false on the first call or without /proc.
func (c *Children) Rates(ctx context.Context) (ChildRates, bool) {
	c.Poll(ctx)
	now := c.clock.Now()
	previousAt := c.at
	read, written, engines, peaks := c.readAcc, c.writeAcc, c.engineAcc, c.nvidiaPeak
	c.at, c.readAcc, c.writeAcc, c.engineAcc, c.nvidiaPeak = now, 0, 0, nil, nil
	seconds := now.Sub(previousAt).Seconds()
	if !c.polled || previousAt.IsZero() || seconds <= 0 {
		return ChildRates{}, false
	}
	rates := ChildRates{ReadBytesPerSec: float64(read) / seconds, WriteBytesPerSec: float64(written) / seconds, GPUPercent: map[string]float64{}}
	for engine, nanoseconds := range engines {
		rates.GPUPercent[engine] += 100 * float64(nanoseconds) / (seconds * 1e9)
	}
	for engine, percent := range peaks {
		rates.GPUPercent[engine] = percent
	}
	return rates, true
}

// descendants lists every process whose ancestry reaches this one.
func (c *Children) descendants() ([]int, bool) {
	entries, err := c.fsys.ReadDir("/proc")
	if err != nil {
		return nil, false
	}
	parent := map[int]int{}
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name)
		if err != nil {
			continue
		}
		stat, ok := c.readText("/proc/" + entry.Name + "/stat")
		if !ok {
			continue
		}
		if end := strings.LastIndexByte(stat, ')'); end >= 0 {
			if fields := strings.Fields(stat[end+1:]); len(fields) > 1 {
				if ppid, err := strconv.Atoi(fields[1]); err == nil {
					parent[pid] = ppid
				}
			}
		}
	}
	var found []int
	for pid := range parent {
		for ancestor, hops := parent[pid], 0; ancestor > 1 && hops < 32; hops++ {
			if ancestor == c.self {
				found = append(found, pid)
				break
			}
			ancestor = parent[ancestor]
		}
	}
	return found, true
}

func (c *Children) readText(path string) (string, bool) {
	file, err := c.fsys.Open(path)
	if err != nil {
		return "", false
	}
	defer file.Close() //nolint:errcheck // read-only
	var text strings.Builder
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		text.WriteString(scanner.Text())
		text.WriteByte('\n')
	}
	return text.String(), true
}

func (c *Children) readIO(pid int) childCounters {
	var counters childCounters
	text, ok := c.readText("/proc/" + strconv.Itoa(pid) + "/io")
	if !ok {
		return counters
	}
	for _, line := range strings.Split(text, "\n") {
		name, value, found := strings.Cut(line, ": ")
		if !found {
			continue
		}
		number, _ := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
		switch name {
		case "rchar":
			counters.read = number
		case "wchar":
			counters.written = number
		}
	}
	return counters
}

// readEngines is the cumulative busy nanoseconds of every drm engine a process holds open, keyed "pid|client|engine";
// one client appearing on several file descriptors counts once.
func (c *Children) readEngines(pid int) map[string]int64 {
	directory := "/proc/" + strconv.Itoa(pid) + "/fdinfo"
	entries, err := c.fsys.ReadDir(directory)
	if err != nil {
		return nil
	}
	engines := map[string]int64{}
	for _, entry := range entries {
		text, ok := c.readText(directory + "/" + entry.Name)
		if !ok || !strings.Contains(text, "drm-") {
			continue
		}
		client := ""
		found := map[string]int64{}
		for _, line := range strings.Split(text, "\n") {
			name, value, cut := strings.Cut(line, ":")
			if !cut {
				continue
			}
			value = strings.TrimSpace(value)
			switch {
			case name == "drm-client-id":
				client = value
			case strings.HasPrefix(name, "drm-engine-") && !strings.HasPrefix(name, "drm-engine-capacity-"):
				nanoseconds, _, _ := strings.Cut(value, " ")
				if number, err := strconv.ParseInt(nanoseconds, 10, 64); err == nil {
					found[strings.TrimPrefix(name, "drm-engine-")] = number
				}
			}
		}
		if client == "" {
			client = entry.Name
		}
		for engine, number := range found {
			engines[strconv.Itoa(pid)+"|"+client+"|"+engine] = number
		}
	}
	return engines
}

// nvidiaPercent is the NVIDIA tool's busy share of the children's processes by unit (sm, enc, dec).
func (c *Children) nvidiaPercent(ctx context.Context, pids []int) map[string]float64 {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, c.nvidia, "pmon", "-c", "1", "-s", "u").Output()
	if err != nil {
		return nil
	}
	return ParseNvidiaPmon(string(output), pids)
}

// ParseNvidiaPmon sums the sm, enc and dec columns of `nvidia-smi pmon -s u` for the listed processes.
func ParseNvidiaPmon(output string, pids []int) map[string]float64 {
	wanted := map[int]bool{}
	for _, pid := range pids {
		wanted[pid] = true
	}
	totals := map[string]float64{}
	var columns []string
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		if fields[0] == "#" {
			if len(fields) > 2 && fields[1] == "gpu" {
				columns = fields[1:]
			}
			continue
		}
		pid, err := strconv.Atoi(fieldAt(fields, columns, "pid"))
		if err != nil || !wanted[pid] {
			continue
		}
		for _, unit := range []string{"sm", "enc", "dec"} {
			if value, err := strconv.ParseFloat(fieldAt(fields, columns, unit), 64); err == nil {
				totals[unit] += value
			}
		}
	}
	return totals
}

func fieldAt(fields, columns []string, name string) string {
	for index, column := range columns {
		if column == name && index < len(fields) {
			return fields[index]
		}
	}
	return ""
}
