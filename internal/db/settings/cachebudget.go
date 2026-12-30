package settings

import (
	"context"
	"strconv"
	"strings"

	"github.com/makearr/Solarr/internal/db/store/gen/settingsdb"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/config"
)

// ADR-60's cache budget keys, the same instance_setting shape auth.required
// already uses.
const (
	KeyCacheMaxBytes      = "cache.max_bytes"
	KeyCacheMaxAgeDays    = "cache.max_age_days"
	KeyCacheImagesShare   = "cache.namespace_share.images"
	KeyCacheMetadataShare = "cache.namespace_share.metadata"
	// KeyCacheMinFreePercent is the share of the cache's filesystem kept free; the cache shrinks to keep it (2026-10-23).
	KeyCacheMinFreePercent = "cache.min_free_percent"
)

// ADR-60's own shipped defaults.
const (
	DefaultCacheMaxBytes             = 0 // automatic: only the disk's free share bounds it
	DefaultCacheMaxAgeDays           = 90
	DefaultCacheImagesSharePercent   = 80
	DefaultCacheMetadataSharePercent = 20
	DefaultCacheMinFreePercent       = 10
	maxCacheMinFreePercent           = 90
)

// CacheBudget is ADR-60's own policy: a total byte ceiling, a per-entry age
// ceiling, and how the total splits between namespaces so images cannot
// starve metadata.
type CacheBudget struct {
	// MaxBytes is the size the cache is held to; 0 is automatic.
	MaxBytes             int64
	MaxAgeDays           int64
	ImagesSharePercent   int64
	MetadataSharePercent int64
	// MinFreePercent of the filesystem under the cache is kept free, the cache shrinking below MaxBytes to keep it; 0 is off.
	MinFreePercent int64
}

// CacheBudget reads the configured budget, or ADR-60's shipped defaults for
// any key nothing has stored yet.
func (s *Snapshot) CacheBudget() CacheBudget {
	return CacheBudget{
		MaxBytes:             s.policyInt(KeyCacheMaxBytes, DefaultCacheMaxBytes),
		MaxAgeDays:           s.policyInt(KeyCacheMaxAgeDays, DefaultCacheMaxAgeDays),
		ImagesSharePercent:   s.policyInt(KeyCacheImagesShare, DefaultCacheImagesSharePercent),
		MetadataSharePercent: s.policyInt(KeyCacheMetadataShare, DefaultCacheMetadataSharePercent),
		MinFreePercent:       s.policyInt(KeyCacheMinFreePercent, DefaultCacheMinFreePercent),
	}
}

func (s *Snapshot) policyInt(key string, fallback int64) int64 {
	value, found := s.policy[key]
	if !found {
		return fallback
	}
	parsed, err := strconv.Atoi(value)
	if err != nil {
		return fallback
	}
	return int64(parsed)
}

// SetCacheBudget writes ADR-60's budget (ADR-44: validated on write). The
// two namespace shares must sum to 100 -- anything else means either some
// capacity is unaccounted for or double-counted, silently.
func (c *Cache) SetCacheBudget(ctx context.Context, cl clock.Clock, budget CacheBudget) error {
	if problems := validateCacheBudget(budget); len(problems) > 0 {
		return problems
	}
	return c.setPolicies(ctx, cl, formatInts(map[string]int64{
		KeyCacheMaxBytes: budget.MaxBytes, KeyCacheMaxAgeDays: budget.MaxAgeDays,
		KeyCacheImagesShare: budget.ImagesSharePercent, KeyCacheMetadataShare: budget.MetadataSharePercent,
		KeyCacheMinFreePercent: budget.MinFreePercent,
	}))
}

func formatInts(values map[string]int64) map[string]string {
	formatted := make(map[string]string, len(values))
	for key, value := range values {
		formatted[key] = strconv.FormatInt(value, 10)
	}
	return formatted
}

func validateCacheBudget(budget CacheBudget) config.Problems {
	var problems config.Problems
	if budget.MaxBytes < 0 {
		problems = append(problems, config.Problem{
			Path: "max_bytes", Value: strconv.FormatInt(budget.MaxBytes, 10), Expectation: "a number of bytes, or 0 for automatic",
		})
	}
	if budget.MaxAgeDays <= 0 {
		problems = append(problems, config.Problem{
			Path: "max_age_days", Value: strconv.FormatInt(budget.MaxAgeDays, 10), Expectation: "a positive number of days",
		})
	}
	if budget.ImagesSharePercent < 0 || budget.MetadataSharePercent < 0 {
		problems = append(problems, config.Problem{
			Path: "namespace_share", Expectation: "both shares must be non-negative",
		})
	}
	if budget.MinFreePercent < 0 || budget.MinFreePercent > maxCacheMinFreePercent {
		problems = append(problems, config.Problem{
			Path: "min_free_percent", Value: strconv.FormatInt(budget.MinFreePercent, 10),
			Expectation: "0 (off) to " + strconv.Itoa(maxCacheMinFreePercent) + " percent of the disk",
		})
	}
	if budget.ImagesSharePercent+budget.MetadataSharePercent != 100 {
		problems = append(problems, config.Problem{
			Path: "namespace_share",
			Value: strconv.FormatInt(budget.ImagesSharePercent, 10) + "+" +
				strconv.FormatInt(budget.MetadataSharePercent, 10),
			Expectation: "the images and metadata shares must sum to 100",
		})
	}
	return problems
}

// ADR-60 measured facts are probed by the cachebudget task, never by a policy write, like root_folder.writable versus read_only.
const (
	keyCacheImagesBytes   = "cache.measured.images_bytes"
	keyCacheMetadataBytes = "cache.measured.metadata_bytes"
	keyCacheMeasuredAt    = "cache.measured.at"
	keyCacheDiskTotal     = "cache.measured.disk_total_bytes"
	keyCacheDiskFree      = "cache.measured.disk_free_bytes"
	keyCacheShrunkTo      = "cache.measured.shrunk_to_bytes"
)

// CacheMeasurement is what the last measurement sweep found. found is false
// until the task has run at least once.
type CacheMeasurement struct {
	ImagesBytes   int64
	MetadataBytes int64
	MeasuredAt    int64
	// DiskTotalBytes and DiskFreeBytes are the filesystem under the cache; 0 when it could not be read.
	DiskTotalBytes, DiskFreeBytes int64
	// ShrunkToBytes is the ceiling the last sweep held the cache to for the disk's free space; 0 when MaxBytes held.
	ShrunkToBytes int64
}

// CacheMeasurement reads the last measurement, or found=false if the task
// has never run.
func (s *Snapshot) CacheMeasurement() (CacheMeasurement, bool) {
	value, found := s.policy[keyCacheMeasuredAt]
	if !found {
		return CacheMeasurement{}, false
	}
	measuredAt, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return CacheMeasurement{}, false
	}
	return CacheMeasurement{
		ImagesBytes: s.policyInt(keyCacheImagesBytes, 0), MetadataBytes: s.policyInt(keyCacheMetadataBytes, 0),
		MeasuredAt: measuredAt, DiskTotalBytes: s.policyInt(keyCacheDiskTotal, 0), DiskFreeBytes: s.policyInt(keyCacheDiskFree, 0),
		ShrunkToBytes: s.policyInt(keyCacheShrunkTo, 0),
	}, true
}

// SetCacheMeasurement records what a measurement sweep found. Not validated
// (ADR-44 governs user input, not a probed fact) -- the same reasoning
// SetRootFolderCapacity's own doc comment gives.
func (c *Cache) SetCacheMeasurement(ctx context.Context, cl clock.Clock, measurement CacheMeasurement) error {
	values := formatInts(map[string]int64{
		keyCacheImagesBytes: measurement.ImagesBytes, keyCacheMetadataBytes: measurement.MetadataBytes,
		keyCacheMeasuredAt: measurement.MeasuredAt, keyCacheDiskTotal: measurement.DiskTotalBytes,
		keyCacheDiskFree: measurement.DiskFreeBytes, keyCacheShrunkTo: measurement.ShrunkToBytes,
	})
	return c.writeFact(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return setInstanceSettings(ctx, queries, cl, values)
	})
}

// picturePrefix keys a media type's picture progress, "wanted,missing", a measured fact like the sizes.
const picturePrefix = "cache.pictures."

// SetPictureProgress records what a media type's last picture sweep wanted to keep and still lacked.
func (c *Cache) SetPictureProgress(ctx context.Context, cl clock.Clock, mediaType string, wanted, missing int) error {
	values := map[string]string{picturePrefix + mediaType: strconv.Itoa(wanted) + "," + strconv.Itoa(missing)}
	return c.writeFact(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return setInstanceSettings(ctx, queries, cl, values)
	})
}

// PictureProgress sums the picture sweeps' last counts; found is false before any has run.
func (s *Snapshot) PictureProgress() (wanted, missing int64, found bool) {
	for key, value := range s.policy {
		if !strings.HasPrefix(key, picturePrefix) {
			continue
		}
		first, second, _ := strings.Cut(value, ",")
		of, _ := strconv.ParseInt(first, 10, 64)
		lacking, _ := strconv.ParseInt(second, 10, 64)
		wanted, missing, found = wanted+of, missing+lacking, true
	}
	return wanted, missing, found
}
