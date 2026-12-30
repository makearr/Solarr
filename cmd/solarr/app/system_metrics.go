package app

import (
	"context"
	"log/slog"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/statistics"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/hitcount"
	"github.com/makearr/Solarr/internal/platform/measure"
	"github.com/makearr/Solarr/internal/platform/procstat"
)

// libraryFiguresEvery spaces the per-library counts: they change slowly, so a row per minute would only be noise.
const libraryFiguresEvery = 10

// runCounts counts finished jobs by type between two minute ticks.
type runCounts struct {
	mu     sync.Mutex
	counts map[string]int
}

func (r *runCounts) add(jobType string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.counts == nil {
		r.counts = map[string]int{}
	}
	r.counts[jobType]++
}

func (r *runCounts) take() map[string]int {
	r.mu.Lock()
	defer r.mu.Unlock()
	taken := r.counts
	r.counts = nil
	return taken
}

// childPollEvery is how often the ffmpeg children are read between the minute samples.
const childPollEvery = 2 * time.Second

// usageEvery is how often the live view of this process is sampled.
const usageEvery = 5 * time.Second

// startUsage keeps the last minutes of this process's CPU, memory and disk IO in memory.
func (p *process) startUsage(ctx context.Context) {
	go func() {
		wall := clock.NewSystem()
		sampler := procstat.New(p.fsys, wall)
		sampler.Rates()
		tick := wall.NewTicker(usageEvery)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C():
				if rates, ok := sampler.Rates(); ok {
					p.usage.Add(0, procstat.Point{
						At: wall.Now(), CPUPercent: rates.CPUPercent, ResidentBytes: rates.ResidentBytes,
						DiskReadBytesPerSec: rates.DiskReadBytesPerSec, DiskWriteBytesPerSec: rates.DiskWriteBytesPerSec,
					})
				}
			}
		}
	}()
}

// startMetrics writes one row per measured figure every minute: the process's own CPU, memory and IO, how its disk
// and network calls answered, and how many scans and metadata jobs finished.
func (p *process) startMetrics(ctx context.Context) {
	go func() {
		wall := clock.NewSystem()
		sampler := procstat.New(p.fsys, wall)
		sampler.Rates()
		children := procstat.NewChildren(p.fsys, wall)
		children.Rates(ctx)
		cacheSeen := map[string][2]int64{}
		var converted int64 = -1
		var lastTranscode []statistics.MetricSample
		ticker := wall.NewTicker(time.Minute)
		defer ticker.Stop()
		// A conversion can start and end between two minute samples; polling the children keeps its figures.
		poll := wall.NewTicker(childPollEvery)
		defer poll.Stop()
		var ticks int
		for {
			select {
			case <-ctx.Done():
				return
			case <-poll.C():
				children.Poll(ctx)
			case <-ticker.C():
				now := wall.Now()
				samples := append(p.minuteSamples(ctx, sampler, children), p.cacheSamples(cacheSeen)...)
				if ticks%libraryFiguresEvery == 0 {
					samples = append(samples, p.libraryFigures(ctx)...)
				}
				// The conversion totals are read every minute and written when they changed, so a finished file shows at once.
				if figures := p.transcodeFigures(ctx); ticks%libraryFiguresEvery == 0 || !slices.Equal(figures, lastTranscode) {
					samples = append(samples, figures...)
					lastTranscode = figures
				}
				samples = append(samples, p.activitySamples(ctx, now.Add(-time.Minute), &converted)...)
				ticks++
				if err := p.metrics.Record(ctx, now.Add(-time.Minute), samples); err != nil {
					p.logger.Warn("write the measured figures", slog.Any("error", err))
				}
				if ticks%60 == 1 {
					if err := p.metrics.Maintain(ctx, now); err != nil {
						p.logger.Warn("roll up the measured figures", slog.Any("error", err))
					}
				}
			}
		}
	}()
}

func (p *process) minuteSamples(ctx context.Context, sampler *procstat.Sampler, children *procstat.Children) []statistics.MetricSample {
	var samples []statistics.MetricSample
	add := func(series, scope string, value float64) {
		samples = append(samples, statistics.MetricSample{Series: series, Scope: scope, Value: value})
	}
	if rates, ok := sampler.Rates(); ok {
		add("process.cpu_percent", "", rates.CPUPercent)
		add("process.resident_bytes", "", float64(rates.ResidentBytes))
		add("process.read_bytes_per_sec", "", rates.ReadBytesPerSec)
		add("process.write_bytes_per_sec", "", rates.WriteBytesPerSec)
		add("process.disk_read_bytes_per_sec", "", rates.DiskReadBytesPerSec)
		add("process.disk_write_bytes_per_sec", "", rates.DiskWriteBytesPerSec)
	}
	var netBytes, netLatency float64
	var netProviders int
	groups := map[string]*diskGroupFigures{}
	for _, stat := range p.timings.rec.Snapshot() {
		switch stat.Kind {
		case measure.Disk:
			group := p.disks.GroupLabel(p.disks.GroupOfPath(stat.Key))
			if groups[group] == nil {
				groups[group] = &diskGroupFigures{}
			}
			groups[group].add(stat)
		case measure.Net:
			add("net.requests_per_min", stat.Key, stat.OpsPerMin)
			add("net.latency_ms", stat.Key, float64(stat.Recent.Microseconds())/1000)
			add("net.bytes_per_sec", stat.Key, stat.BytesPerSec)
			netBytes += stat.BytesPerSec
			if stat.Recent > 0 {
				netLatency += float64(stat.Recent.Microseconds()) / 1000
				netProviders++
			}
		}
	}
	watches := map[string]int{}
	if p.watch != nil {
		for root, count := range p.watch.Status().ByRoot {
			if group, _, found := p.disks.GroupOfRoot(root); found {
				watches[p.disks.GroupLabel(group)] += count
			}
		}
	}
	var storageBytes float64
	for _, figures := range groups {
		storageBytes += figures.bytesPerSec
	}
	add("storage.bytes_per_sec", "solarr", storageBytes)
	if rates, ok := children.Rates(ctx); ok {
		add("storage.bytes_per_sec", "ffmpeg_read", rates.ReadBytesPerSec)
		add("storage.bytes_per_sec", "ffmpeg_write", rates.WriteBytesPerSec)
		for engine, percent := range rates.GPUPercent {
			add("gpu.percent", engine, percent)
		}
	}
	for group, figures := range groups {
		add("diskgroup.calls_per_min", group, figures.calls)
		add("diskgroup.latency_ms", group, figures.meanLatencyMs())
		add("diskgroup.bytes_per_sec", group, figures.bytesPerSec)
		add("diskgroup.degradation", group, figures.degradation)
	}
	for group, count := range watches {
		add("diskgroup.watches", group, float64(count))
	}
	add("net.bytes_per_sec", "", netBytes)
	if netProviders > 0 {
		add("net.latency_ms", "", netLatency/float64(netProviders))
	}
	scans, metadata := 0, 0
	for jobType, count := range p.runs.take() {
		definition, found := p.jobRegistry.Lookup(jobs.Type(jobType))
		if !found {
			continue
		}
		switch definition.Pool {
		case jobs.PoolScan, jobs.PoolRescan:
			scans += count
		case jobs.PoolMetadata:
			metadata += count
		}
	}
	// The download clients' own speed, summed and per client; one failing client is left out of the minute.
	if job := p.pollJob(); job != nil {
		ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		_, statuses, err := job.Queue(ctx)
		cancel()
		if err == nil {
			var total float64
			for _, status := range statuses {
				if status.Err != nil || status.Status.Paused {
					continue
				}
				add("downloads.bytes_per_sec", status.Name, float64(status.Status.SpeedBytesPerSec))
				total += float64(status.Status.SpeedBytesPerSec)
			}
			add("downloads.bytes_per_sec", "", total)
		}
	}
	add("jobs.scans_per_min", "", float64(scans))
	add("jobs.metadata_per_min", "", float64(metadata))
	return samples
}

// diskGroupFigures is what Solarr's disk calls on every folder of one disk group add up to in a minute.
type diskGroupFigures struct {
	calls, bytesPerSec, degradation float64
	latencyMs                       float64
	timed                           int
}

func (g *diskGroupFigures) add(stat measure.Stat) {
	g.calls += stat.OpsPerMin
	g.bytesPerSec += stat.BytesPerSec
	g.degradation = max(g.degradation, stat.Degradation)
	if stat.Recent > 0 {
		g.latencyMs += float64(stat.Recent.Microseconds()) / 1000
		g.timed++
	}
}

func (g *diskGroupFigures) meanLatencyMs() float64 {
	if g.timed == 0 {
		return 0
	}
	return g.latencyMs / float64(g.timed)
}

// libraryFigures are each library's item and file counts and the bytes on its folders.
func (p *process) libraryFigures(ctx context.Context) []statistics.MetricSample {
	snapshot := p.cache.Snapshot()
	bytesByRoot := map[int64]int64{}
	physical := library.NewPhysical(p.library)
	for _, root := range snapshot.RootFolders() {
		// Read from the library itself: the capacity sweep's figure stays zero until it has run for the root.
		bytesByRoot[root.ID] = root.LibraryBytes
		if held, err := physical.LibraryBytes(ctx, root.ID); err == nil {
			bytesByRoot[root.ID] = held
		}
	}
	counters := library.NewCounters(p.library)
	var samples []statistics.MetricSample
	for _, category := range snapshot.Categories() {
		scope := strconv.FormatInt(category.ID, 10)
		values, err := counters.Counters(ctx, "category:"+scope)
		if err != nil {
			continue
		}
		var bytes int64
		for _, attachment := range snapshot.CategoryRoots() {
			if attachment.CategoryID == category.ID {
				bytes += bytesByRoot[attachment.RootFolderID]
			}
		}
		samples = append(samples,
			statistics.MetricSample{Series: "library.items", Scope: scope, Value: float64(values["works"])},
			statistics.MetricSample{Series: "library.files", Scope: scope, Value: float64(values["files"])},
			statistics.MetricSample{Series: "library.bytes", Scope: scope, Value: float64(bytes)},
		)
	}
	return samples
}

// cacheSamples are the picture and metadata caches' size against their share of the budget, and how their lookups
// answered since the previous minute.
func (p *process) cacheSamples(seen map[string][2]int64) []statistics.MetricSample {
	var samples []statistics.MetricSample
	add := func(series, scope string, value float64) {
		samples = append(samples, statistics.MetricSample{Series: series, Scope: scope, Value: value})
	}
	snapshot := p.cache.Snapshot()
	if measured, found := snapshot.CacheMeasurement(); found {
		budget := snapshot.CacheBudget()
		add("cache.bytes", "images", float64(measured.ImagesBytes))
		add("cache.bytes", "metadata", float64(measured.MetadataBytes))
		if budget.MaxBytes > 0 {
			add("cache.budget_bytes", "images", float64(budget.MaxBytes*budget.ImagesSharePercent/100))
			add("cache.budget_bytes", "metadata", float64(budget.MaxBytes*budget.MetadataSharePercent/100))
		}
	}
	for scope, counter := range map[string]*hitcount.Counter{"images": &p.imageLookups, "metadata": &p.metadataLookups} {
		hits, misses := counter.Totals()
		samples = append(samples, lookupSamples(seen, scope, hits, misses)...)
	}
	return samples
}

// lookupSamples are one cache's lookups since the previous call: hits, misses and, when there were any, the share hit.
func lookupSamples(seen map[string][2]int64, scope string, hits, misses int64) []statistics.MetricSample {
	before := seen[scope]
	seen[scope] = [2]int64{hits, misses}
	dh, dm := hits-before[0], misses-before[1]
	if dh < 0 || dm < 0 {
		return nil
	}
	samples := []statistics.MetricSample{
		{Series: "cache.hits_per_min", Scope: scope, Value: float64(dh)},
		{Series: "cache.misses_per_min", Scope: scope, Value: float64(dm)},
	}
	if dh+dm > 0 {
		samples = append(samples, statistics.MetricSample{Series: "cache.hit_percent", Scope: scope, Value: 100 * float64(dh) / float64(dh+dm)})
	}
	return samples
}

// transcodeFigures are the conversions' running totals, over everything and per library: files converted, bytes saved
// and encoding seconds; a restore takes its share back out of them.
func (p *process) transcodeFigures(ctx context.Context) []statistics.MetricSample {
	perLibrary, all, err := statistics.NewTranscodes(p.statistics).Totals(ctx)
	if err != nil {
		return nil
	}
	return transcodeSamples(perLibrary, all)
}

func transcodeSamples(perLibrary []statistics.TranscodeTotal, all statistics.TranscodeTotal) []statistics.MetricSample {
	byLibrary := map[int64]*statistics.TranscodeTotal{}
	var order []int64
	for _, total := range perLibrary {
		if byLibrary[total.CategoryID] == nil {
			byLibrary[total.CategoryID] = &statistics.TranscodeTotal{}
			order = append(order, total.CategoryID)
		}
		sum := byLibrary[total.CategoryID]
		sum.Files += total.Files
		sum.OriginalBytes += total.OriginalBytes
		sum.ResultBytes += total.ResultBytes
		sum.EncodeSeconds += total.EncodeSeconds
	}
	var samples []statistics.MetricSample
	add := func(scope string, total statistics.TranscodeTotal) {
		samples = append(samples,
			statistics.MetricSample{Series: "transcode.files", Scope: scope, Value: float64(total.Files)},
			statistics.MetricSample{Series: "transcode.saved_bytes", Scope: scope, Value: float64(total.OriginalBytes - total.ResultBytes)},
			statistics.MetricSample{Series: "transcode.encode_seconds", Scope: scope, Value: float64(total.EncodeSeconds)},
		)
	}
	add("", all)
	for _, id := range order {
		add(strconv.FormatInt(id, 10), *byLibrary[id])
	}
	return samples
}

// activitySamples are the searches, grabs, imports and failures of the minute that ended and the files converted in it.
func (p *process) activitySamples(ctx context.Context, minute time.Time, converted *int64) []statistics.MetricSample {
	start := minute.Truncate(time.Minute)
	activity, err := statistics.ActivityBetween(ctx, p.statistics, start, start.Add(time.Minute))
	if err != nil {
		return nil
	}
	samples := []statistics.MetricSample{
		{Series: "activity.searches_per_min", Value: float64(activity.Searches)},
		{Series: "activity.grabs_per_min", Value: float64(activity.Grabbed)},
		{Series: "activity.imports_per_min", Value: float64(activity.Imported)},
		{Series: "activity.failures_per_min", Value: float64(activity.Failed)},
	}
	if _, all, err := statistics.NewTranscodes(p.statistics).Totals(ctx); err == nil {
		if *converted >= 0 {
			samples = append(samples, statistics.MetricSample{Series: "activity.transcodes_per_min", Value: float64(max(0, all.Files-*converted))})
		}
		*converted = all.Files
	}
	return samples
}
