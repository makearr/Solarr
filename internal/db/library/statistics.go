package library

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// The metrics the rollup writes into stat_rollup (period 0, the current snapshot). A row's dimension is
// "<category id>|<key>"; value and count are what each says below.
const (
	// StatFilesByCodec: value bytes, count files, key the audio codec.
	StatFilesByCodec = "files_by_codec"
	// The video breakdowns of a TV library: value bytes, count files, key the measured value.
	StatFilesByVideoCodec = "files_by_video_codec"
	StatFilesByResolution = "files_by_resolution"
	StatFilesByHDR        = "files_by_hdr"
	StatFilesByAudio      = "files_by_audio"
	// StatFilesBySize: every file of any media type by size bucket, value bytes, count files, key the bucket.
	StatFilesBySize = "files_by_size"
	// StatSeriesSize: a video library's biggest series, key "<work id>|<title>", value bytes, count files.
	StatSeriesSize = "series_size"
	// StatSeriesGaps: series with monitored episodes still without a file, key "<work id>|<title>", value the aired
	// ones (missing), count the ones still to air.
	StatSeriesGaps = "series_gaps"
	// StatSizePerHour: key "<resolution> <codec>", value bytes per hour of picture, count files.
	StatSizePerHour = "size_per_hour"
	// StatVideoBitrate: the same keys, value the average video bitrate in kbit/s, count files.
	StatVideoBitrate = "video_bitrate"
	// StatAlbumsByState: value and count the monitored albums, key their desired state.
	StatAlbumsByState = "albums_by_state"
	// StatDownloadsByState: value and count the downloads of the last 30 days, key their state.
	StatDownloadsByState = "downloads_by_state"
	// StatFilesUnidentified: files awaiting manual identification, count files, key "files".
	StatFilesUnidentified = "files_unidentified"
	// StatGrowthByMonth: value bytes, count files first seen in the month, key "YYYY-MM".
	StatGrowthByMonth = "growth_by_month"
	// StatDecisionsByOutcome: value and count the release decisions of the last 30 days, key ACCEPT, REJECT or DEFER;
	// counted in statistics.db, where the decisions are.
	StatDecisionsByOutcome = "decisions_by_outcome"
	// StatSearches: value and count the searches of the last 30 days (key "searched") and those that found a release
	// the library accepts (key "found"); counted in statistics.db, where the search log is.
	StatSearches = "searches"
	// StatIndexers: per indexer name and history kind ("grabbed", "imported" or "failed") the events of the last 30 days,
	// value and count; counted in statistics.db, where history is.
	StatIndexers = "indexers"
	// StatFilesBelowCutoff: per library and media type (key), value the files that miss the library's cutoff and count
	// the files judged; written by the cutoff check, not by the rollup.
	StatFilesBelowCutoff = "files_below_cutoff"
	// StatFilesBelowTarget: per library and media type (key), value the files that miss the library's target and count
	// the files judged; written by the cutoff check.
	StatFilesBelowTarget = "files_below_target"
	// StatWorstFiles: per library, key "<media type>|<work id>|<media ref>|<percent>|<title>" (the title last as it may
	// hold "|"), value the percent; the files furthest from the target, written by the cutoff check.
	StatWorstFiles = "worst_files"
	// StatMostSearched: the wanted items searched most that are still missing, key "<work id>|<title>", value the
	// searches, count when the last ran (Unix seconds).
	StatMostSearched = "most_searched"
)

// The keys of StatSearches.
const (
	SearchesKeySearched = "searched"
	SearchesKeyFound    = "found"
)

// topSeries is how many series the size and gap lists keep per library; topSearched the most-searched list.
const (
	topSeries   = 20
	topBiggest  = 6
	topSearched = 10
)

// MostSearchedKey is a StatMostSearched key: "<work id>|<media ref>|<lead>|<title>", the title last as it may hold "|".
func MostSearchedKey(workID int64, mediaRef, lead, title string) string {
	return fmt.Sprintf("%d|%s|%s|%s", workID, mediaRef, strings.ReplaceAll(lead, "|", "/"), title)
}

// StatisticsWindowDays is how far back the download figures reach.
const StatisticsWindowDays = 30

// Statistics is section 21.12's rollup: a background job computes it, the statistics page only reads it.
type Statistics struct {
	store *store.Store
	gaps  []GapRule
}

// GapRule says which media type owes its parts one by one (episodes), and which of its part refs are specials that never
// count as missing (a SQL LIKE pattern). The media type supplies it; the statistics name no type.
type GapRule struct{ MediaType, SpecialsPattern string }

// WithGaps counts the series gaps of the given media types.
func (s Statistics) WithGaps(rules []GapRule) Statistics {
	s.gaps = rules
	return s
}

// NewStatistics builds it over an open library store.
func NewStatistics(opened *store.Store) Statistics { return Statistics{store: opened} }

// StatRow is one figure the rollup stores in statistics.db: a metric's value for a dimension "<category id>|<key>".
type StatRow struct {
	Metric, Dimension string
	Value             float64
	Count             int64
}

// ComputedMetrics are the metrics Figures answers, which a rollup replaces whole.
var ComputedMetrics = []string{
	StatSeriesSize, StatSeriesGaps, StatSizePerHour, StatVideoBitrate, StatFilesByCodec, StatFilesByVideoCodec,
	StatFilesByResolution, StatFilesByHDR, StatFilesByAudio, StatAlbumsByState, StatDownloadsByState, StatGrowthByMonth,
	StatMostSearched, StatFilesUnidentified, StatFilesBySize,
}

// Figures measures every computed metric from library.db; the caller stores them in statistics.db. categoryOfRoot
// says which library each root folder belongs to (settings.db owns that, so the caller composes it); a root in none
// is left out.
func (s Statistics) Figures(ctx context.Context, categoryOfRoot map[int64]int64, now int64) ([]StatRow, error) {
	reader := librarydb.New(s.store.Read())
	codecs, err := reader.AggregateFilesByRootAndCodec(ctx)
	if err != nil {
		return nil, fmt.Errorf("library: statistics: files: %w", err)
	}
	albums, err := reader.AggregateAlbumsByCategoryAndState(ctx)
	if err != nil {
		return nil, fmt.Errorf("library: statistics: albums: %w", err)
	}
	downloads, err := reader.AggregateAcquisitionsByCategoryAndState(ctx, now-StatisticsWindowDays*86_400)
	if err != nil {
		return nil, fmt.Errorf("library: statistics: downloads: %w", err)
	}

	added, err := reader.AggregateFilesAddedByRootAndMonth(ctx)
	if err != nil {
		return nil, fmt.Errorf("library: statistics: growth: %w", err)
	}

	video, err := reader.AggregateFilesByRootAndVideo(ctx)
	if err != nil {
		return nil, fmt.Errorf("library: statistics: video: %w", err)
	}

	seriesSize, err := reader.AggregateSeriesSize(ctx)
	if err != nil {
		return nil, fmt.Errorf("library: statistics: series size: %w", err)
	}
	var seriesGaps []librarydb.AggregateSeriesGapsRow
	for _, rule := range s.gaps {
		rows, err := reader.AggregateSeriesGaps(ctx, librarydb.AggregateSeriesGapsParams{
			Today: sql.NullString{String: time.Unix(now, 0).UTC().Format("2006-01-02"), Valid: true}, MediaType: rule.MediaType, SpecialsPattern: rule.SpecialsPattern,
		})
		if err != nil {
			return nil, fmt.Errorf("library: statistics: series gaps: %w", err)
		}
		seriesGaps = append(seriesGaps, rows...)
	}
	perHour, err := reader.AggregateSizePerHour(ctx)
	if err != nil {
		return nil, fmt.Errorf("library: statistics: size per hour: %w", err)
	}
	unidentified, err := reader.AggregateUnidentifiedByRoot(ctx)
	if err != nil {
		return nil, fmt.Errorf("library: statistics: unidentified: %w", err)
	}
	mostSearched, err := reader.ListMostSearchedMissing(ctx)
	if err != nil {
		return nil, fmt.Errorf("library: statistics: most searched: %w", err)
	}

	figures := newFigureSums(categoryOfRoot)
	taken := map[string]int{}
	// top adds a row while its library's list of the metric is shorter than limit; the reads are ordered biggest first.
	top := func(metric string, categoryID int64, limit int, key string, value float64, count int64) {
		list := metric + "/" + strconv.FormatInt(categoryID, 10)
		if taken[list] < limit {
			taken[list]++
			figures.add(metric, categoryID, key, value, count)
		}
	}
	for _, row := range seriesSize {
		top(StatSeriesSize, row.CategoryID, topBiggest, fmt.Sprintf("%d|%s", row.WorkID, row.Title), float64(row.Bytes), row.Files)
	}
	for _, row := range seriesGaps {
		top(StatSeriesGaps, row.CategoryID, topSeries, fmt.Sprintf("%d|%s", row.WorkID, row.Title), float64(row.Missing), row.Unaired)
	}
	for _, row := range mostSearched {
		top(StatMostSearched, row.CategoryID, topSearched, MostSearchedKey(row.WorkID, row.MediaRef, row.LeadName, row.Title), float64(row.SearchCount), row.LastSearchedAt)
	}
	type pictureTotal struct{ bytes, duration, files, bitrateSum int64 }
	type picture struct {
		category int64
		key      string
	}
	pictures := map[picture]*pictureTotal{}
	for _, row := range perHour {
		category, found := categoryOfRoot[row.RootFolderID]
		if !found {
			continue
		}
		key := picture{category, row.Resolution + " " + row.VideoCodec}
		total := pictures[key]
		if total == nil {
			total = &pictureTotal{}
			pictures[key] = total
		}
		total.bytes += row.Bytes
		total.duration += row.DurationMs
		total.files += row.Files
		total.bitrateSum += row.VideoBitrate * row.Files
	}
	for of, total := range pictures {
		if total.duration > 0 && total.files > 0 {
			figures.add(StatSizePerHour, of.category, of.key, float64(total.bytes)/(float64(total.duration)/3_600_000), total.files)
			figures.add(StatVideoBitrate, of.category, of.key, float64(total.bitrateSum)/float64(total.files)/1000, total.files)
		}
	}
	for _, row := range video {
		audio := row.AudioCodec
		if row.AudioChannels != "" {
			audio += " " + row.AudioChannels
		}
		for metric, key := range map[string]string{
			StatFilesByVideoCodec: row.VideoCodec, StatFilesByResolution: row.Resolution, StatFilesByHDR: row.Hdr, StatFilesByAudio: audio,
		} {
			figures.addOnRoot(metric, row.RootFolderID, key, row.Bytes, row.Files)
		}
	}
	sizes, err := reader.AggregateFilesByRootAndSize(ctx)
	if err != nil {
		return nil, fmt.Errorf("library: statistics: file sizes: %w", err)
	}
	for _, row := range sizes {
		figures.addOnRoot(StatFilesBySize, row.RootFolderID, row.Bucket, row.Bytes, row.Files)
	}
	for _, row := range codecs {
		figures.addOnRoot(StatFilesByCodec, row.RootFolderID, row.Codec, row.Bytes, row.Files)
	}
	for _, row := range added {
		figures.addOnRoot(StatGrowthByMonth, row.RootFolderID, row.Month, row.Bytes, row.Files)
	}
	for _, row := range unidentified {
		figures.addOnRoot(StatFilesUnidentified, row.RootFolderID, "files", row.Files, row.Files)
	}
	for _, row := range albums {
		figures.add(StatAlbumsByState, row.CategoryID, row.State, float64(row.Albums), row.Albums)
	}
	for _, row := range downloads {
		figures.add(StatDownloadsByState, row.CategoryID, row.State, float64(row.Downloads), row.Downloads)
	}
	return figures.rows, nil
}

// figureSums gathers the rollup's rows, adding what lands on one metric and dimension twice (a library on two roots).
type figureSums struct {
	categoryOfRoot map[int64]int64
	rows           []StatRow
	at             map[[2]string]int
}

func newFigureSums(categoryOfRoot map[int64]int64) *figureSums {
	return &figureSums{categoryOfRoot: categoryOfRoot, at: map[[2]string]int{}}
}

func (f *figureSums) add(metric string, categoryID int64, key string, value float64, count int64) {
	dimension := dimensionOf(categoryID, key)
	at, held := f.at[[2]string{metric, dimension}]
	if !held {
		at = len(f.rows)
		f.at[[2]string{metric, dimension}] = at
		f.rows = append(f.rows, StatRow{Metric: metric, Dimension: dimension})
	}
	f.rows[at].Value += value
	f.rows[at].Count += count
}

// addOnRoot is add for a figure measured per root folder; a root in no library is left out.
func (f *figureSums) addOnRoot(metric string, rootFolderID int64, key string, value, count int64) {
	if category, found := f.categoryOfRoot[rootFolderID]; found {
		f.add(metric, category, key, float64(value), count)
	}
}

func dimensionOf(categoryID int64, key string) string {
	return strconv.FormatInt(categoryID, 10) + "|" + key
}

// ArtistHeld is an artist with something held in a library: their MusicBrainz id and the release groups held.
type ArtistHeld struct {
	PersonID      int64
	Name          string
	ArtistMBID    string
	ReleaseGroups []string
}

// ArtistsHeld lists the artists with an album held in categoryID, with the release groups held, by person id.
func (s Statistics) ArtistsHeld(ctx context.Context, categoryID int64) ([]ArtistHeld, error) {
	rows, err := librarydb.New(s.store.Read()).ListHeldReleaseGroupsByArtist(ctx, categoryID)
	if err != nil {
		return nil, fmt.Errorf("library: artists held: %w", err)
	}
	var artists []ArtistHeld
	for _, row := range rows {
		if len(artists) == 0 || artists[len(artists)-1].PersonID != row.PersonID {
			artists = append(artists, ArtistHeld{PersonID: row.PersonID, Name: row.Name, ArtistMBID: row.ArtistMbid})
		}
		if row.ReleaseGroupMbid != "" {
			last := &artists[len(artists)-1]
			last.ReleaseGroups = append(last.ReleaseGroups, row.ReleaseGroupMbid)
		}
	}
	return artists, nil
}
