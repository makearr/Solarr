// Package cachebudget is ADR-60's bounded cache: measured size per namespace, age-ordered eviction in whichever is over budget, and an always-safe manual clear (Invariant 5).
// Images are a flat directory evicted through fsx; metadata is metacache's SQLite cache, evicted by deleting rows, which frees logical bytes but does not shrink metadata.db without a VACUUM this package deliberately skips.
package cachebudget

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"math"
	"path/filepath"
	"slices"
	"time"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/metadata/metacache"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

// NamespaceReport is one namespace's measured size.
type NamespaceReport struct {
	Bytes int64
}

// percentOf avoids overflowing the intermediate multiplication for large byte budgets.
func percentOf(bytes, percent int64) int64 {
	if bytes <= 0 || percent <= 0 {
		return 0
	}
	if percent >= 100 {
		return bytes
	}
	return (bytes/100)*percent + (bytes%100)*percent/100
}

// Report is what one measurement pass found, both namespaces together.
type Report struct {
	Images, Metadata NamespaceReport
	MeasuredAt       time.Time
	// DiskTotalBytes and DiskFreeBytes are the filesystem under the cache, 0 when unreadable.
	DiskTotalBytes, DiskFreeBytes int64
}

// Result is what one enforcement pass did, on top of its own final Report.
type Result struct {
	Report                         Report
	ImagesEvicted, MetadataEvicted int64
	// ShrunkToBytes is the ceiling the disk's free space held the cache to, 0 when MaxBytes held.
	ShrunkToBytes int64
}

// Config is everything a Sweep needs. Every field is required.
type Config struct {
	FS fsx.FS
	// Dir is the cache directory, whose filesystem's free space MinFreePercent keeps.
	Dir       string
	ImagesDir string
	Metadata  metacache.Cache
	Cache     *settings.Cache
	Clock     clock.Clock
	Logger    *slog.Logger
}

// Sweep measures, enforces and clears the cache.
type Sweep struct {
	fs        fsx.FS
	dir       string
	imagesDir string
	metadata  metacache.Cache
	cache     *settings.Cache
	clock     clock.Clock
	logger    *slog.Logger
}

// NewSweep builds a Sweep.
func NewSweep(config Config) *Sweep {
	logger := config.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return &Sweep{
		fs: config.FS, dir: config.Dir, imagesDir: config.ImagesDir, metadata: config.Metadata,
		cache: config.Cache, clock: config.Clock, logger: logger,
	}
}

// Measure answers each namespace's current size, without evicting anything,
// and does not persist the result -- callers that want it recorded call
// Enforce, which always measures at the end of its own pass.
func (s *Sweep) Measure(ctx context.Context) (Report, error) {
	images, err := s.listImages()
	if err != nil {
		return Report{}, fmt.Errorf("cachebudget: measure images: %w", err)
	}
	return s.measure(ctx, images.bytes)
}

func (s *Sweep) measure(ctx context.Context, imagesBytes int64) (Report, error) {
	metadataBytes, err := s.metadata.SizeBytes(ctx)
	if err != nil {
		return Report{}, fmt.Errorf("cachebudget: measure metadata: %w", err)
	}

	report := Report{
		Images:     NamespaceReport{Bytes: imagesBytes},
		Metadata:   NamespaceReport{Bytes: metadataBytes},
		MeasuredAt: s.clock.Now(),
	}
	if total, free, err := s.fs.DiskUsage(s.dir); err == nil {
		report.DiskTotalBytes, report.DiskFreeBytes = total, free
	}
	return report, nil
}

// heldToFreeSpace lowers the budget's ceiling by however far the disk under the cache is below MinFreePercent free;
// answers the lowered ceiling, or 0 when the budget stands (user, 2026-10-23).
func (s *Sweep) heldToFreeSpace(ctx context.Context, imagesBytes int64, budget *settings.CacheBudget) (int64, error) {
	// Automatic has no size of its own, so only the disk's free share lowers it.
	if budget.MaxBytes <= 0 {
		budget.MaxBytes = math.MaxInt64
	}
	if budget.MinFreePercent <= 0 {
		return 0, nil
	}
	now, err := s.measure(ctx, imagesBytes)
	if err != nil {
		return 0, err
	}
	if now.DiskTotalBytes <= 0 {
		return 0, nil
	}
	short := percentOf(now.DiskTotalBytes, budget.MinFreePercent) - now.DiskFreeBytes
	if short <= 0 {
		return 0, nil
	}
	used := now.Images.Bytes
	if now.Metadata.Bytes > 0 && used > int64(^uint64(0)>>1)-now.Metadata.Bytes {
		used = math.MaxInt64
	} else {
		used += now.Metadata.Bytes
	}
	ceiling := max(0, used-short)
	if ceiling >= budget.MaxBytes {
		return 0, nil
	}
	s.logger.WarnContext(ctx, "cache disk short of its free space: shrinking the cache",
		slog.Int64("short_bytes", short), slog.Int64("ceiling_bytes", ceiling))
	budget.MaxBytes = ceiling
	return ceiling, nil
}

// Enforce applies ADR-60's triggers in order, max_age unconditionally then age-ordered eviction in whichever namespace is still over its share, and records the final measurement.
func (s *Sweep) Enforce(ctx context.Context, budget settings.CacheBudget) (Result, error) {
	cutoff := s.clock.Now().AddDate(0, 0, -int(budget.MaxAgeDays))

	images, err := s.listImages()
	if err != nil {
		return Result{}, fmt.Errorf("cachebudget: list images: %w", err)
	}
	imagesAgeEvicted := s.pruneImagesOlderThan(&images, cutoff)
	metadataAgeEvicted, err := s.metadata.DeleteOlderThan(ctx, cutoff)
	if err != nil {
		return Result{}, fmt.Errorf("cachebudget: prune metadata by age: %w", err)
	}

	shrunkTo, err := s.heldToFreeSpace(ctx, images.bytes, &budget)
	if err != nil {
		return Result{}, fmt.Errorf("cachebudget: free space: %w", err)
	}
	imagesBudgetBytes := percentOf(budget.MaxBytes, budget.ImagesSharePercent)
	metadataBudgetBytes := percentOf(budget.MaxBytes, budget.MetadataSharePercent)

	imagesBudgetEvicted := s.evictOldestImagesUntilUnder(&images, imagesBudgetBytes)
	metadataBudgetEvicted, err := s.evictOldestMetadataUntilUnder(ctx, metadataBudgetBytes)
	if err != nil {
		return Result{}, fmt.Errorf("cachebudget: evict metadata by budget: %w", err)
	}

	report, err := s.measure(ctx, images.bytes)
	if err != nil {
		return Result{}, err
	}
	if err := s.cache.SetCacheMeasurement(ctx, s.clock, settings.CacheMeasurement{
		ImagesBytes: report.Images.Bytes, MetadataBytes: report.Metadata.Bytes,
		MeasuredAt: report.MeasuredAt.Unix(), DiskTotalBytes: report.DiskTotalBytes, DiskFreeBytes: report.DiskFreeBytes,
		ShrunkToBytes: shrunkTo,
	}); err != nil {
		return Result{}, fmt.Errorf("cachebudget: record measurement: %w", err)
	}

	return Result{
		Report:          report,
		ImagesEvicted:   imagesAgeEvicted + imagesBudgetEvicted,
		MetadataEvicted: metadataAgeEvicted + metadataBudgetEvicted,
		ShrunkToBytes:   shrunkTo,
	}, nil
}

// Clear removes everything in both namespaces (Invariant 5: always safe --
// a miss just costs a re-fetch, never data).
func (s *Sweep) Clear(ctx context.Context) error {
	images, err := s.listImages()
	if err != nil {
		return fmt.Errorf("cachebudget: clear: list images: %w", err)
	}
	var errs []error
	for _, file := range images.files {
		if err := s.fs.Remove(file.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("cachebudget: clear: %w", errors.Join(errs...))
	}

	if err := s.metadata.Clear(ctx); err != nil {
		return fmt.Errorf("cachebudget: clear: %w", err)
	}

	now := s.clock.Now()
	return s.cache.SetCacheMeasurement(ctx, s.clock, settings.CacheMeasurement{MeasuredAt: now.Unix()})
}

// Shrink removes what nothing has asked for within unusedFor: images by their last use (a cache hit renews it) and
// provider responses by their age. It answers what it removed.
func (s *Sweep) Shrink(ctx context.Context, unusedFor time.Duration) (Result, error) {
	cutoff := s.clock.Now().Add(-unusedFor)
	images, err := s.listImages()
	if err != nil {
		return Result{}, fmt.Errorf("cachebudget: shrink images: %w", err)
	}
	imagesEvicted := s.pruneImagesOlderThan(&images, cutoff)
	metadata, err := s.metadata.DeleteOlderThan(ctx, cutoff)
	if err != nil {
		return Result{}, fmt.Errorf("cachebudget: shrink metadata: %w", err)
	}
	report, err := s.measure(ctx, images.bytes)
	if err != nil {
		return Result{}, err
	}
	if err := s.cache.SetCacheMeasurement(ctx, s.clock, settings.CacheMeasurement{
		ImagesBytes: report.Images.Bytes, MetadataBytes: report.Metadata.Bytes,
		MeasuredAt: report.MeasuredAt.Unix(), DiskTotalBytes: report.DiskTotalBytes, DiskFreeBytes: report.DiskFreeBytes,
	}); err != nil {
		return Result{}, fmt.Errorf("cachebudget: record measurement: %w", err)
	}
	return Result{Report: report, ImagesEvicted: imagesEvicted, MetadataEvicted: metadata}, nil
}

type imageFile struct {
	path    string
	size    int64
	modTime time.Time
}

// imageSet is the image folder as one pass sees it: listed once, since each listing asks the disk about every file.
type imageSet struct {
	files []imageFile
	bytes int64
}

// listImages answers every file directly under imagesDir; a missing directory (a fresh install) is an empty namespace.
func (s *Sweep) listImages() (imageSet, error) {
	entries, err := s.fs.ReadDir(s.imagesDir)
	if errors.Is(err, fs.ErrNotExist) {
		return imageSet{}, nil
	}
	if err != nil {
		return imageSet{}, err
	}

	var images imageSet
	for _, entry := range entries {
		if entry.IsDir {
			continue
		}
		path := filepath.Join(s.imagesDir, entry.Name)
		info, err := s.fs.Stat(path)
		if err != nil {
			// Removed between ReadDir and Stat -- not this sweep's problem.
			s.logger.Debug("cache sweep: file vanished mid-walk", slog.String("path", path), slog.Any("error", err))
			continue
		}
		images.files = append(images.files, imageFile{path: path, size: info.Size, modTime: info.ModTime})
		images.bytes += info.Size
	}
	return images, nil
}

func (s *Sweep) pruneImagesOlderThan(images *imageSet, cutoff time.Time) int64 {
	return s.evictImages(images, "cache sweep: could not remove an aged-out image", func(file imageFile) bool {
		return file.modTime.Before(cutoff)
	})
}

func (s *Sweep) evictOldestImagesUntilUnder(images *imageSet, budgetBytes int64) int64 {
	slices.SortFunc(images.files, func(a, b imageFile) int { return a.modTime.Compare(b.modTime) })
	return s.evictImages(images, "cache sweep: could not remove an over-budget image", func(imageFile) bool {
		return images.bytes > budgetBytes
	})
}

// evictImages removes the images unwanted picks and takes them out of the set; one that cannot be removed stays counted.
func (s *Sweep) evictImages(images *imageSet, failure string, unwanted func(imageFile) bool) int64 {
	var evicted int64
	kept := images.files[:0]
	for _, file := range images.files {
		if !unwanted(file) {
			kept = append(kept, file)
			continue
		}
		if err := s.fs.Remove(file.path); err != nil {
			s.logger.Warn(failure, slog.String("path", file.path), slog.Any("error", err))
			kept = append(kept, file)
			continue
		}
		images.bytes -= file.size
		evicted++
	}
	images.files = kept
	return evicted
}

// metadataEvictionChunk is how many entries one eviction transaction removes.
const metadataEvictionChunk = 200

// evictOldestMetadataUntilUnder removes a chunk at a time against a running total and measures the cache once; it may
// over-evict by up to one chunk less one entry, which a cache can afford.
func (s *Sweep) evictOldestMetadataUntilUnder(ctx context.Context, budgetBytes int64) (int64, error) {
	size, err := s.metadata.SizeBytes(ctx)
	if err != nil {
		return 0, err
	}
	var evicted int64
	for size > budgetBytes {
		removed, bytes, err := s.metadata.DeleteOldest(ctx, metadataEvictionChunk)
		if err != nil {
			return evicted, err
		}
		evicted += removed
		size -= bytes
		if removed == 0 {
			// Over budget with nothing left to evict; looping further would spin forever.
			return evicted, nil
		}
	}
	return evicted, nil
}
