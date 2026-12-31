package library

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// CalendarEntry is one release in a date window.
type CalendarEntry struct {
	WorkID int64
	Title  string
	Artist string
	// Subtype is MusicBrainz's own vocabulary ("Album", "Single", ...),
	// empty when the work has none yet.
	Subtype string
	// ReleaseDate is a partial ISO date as the provider gave it: "2024",
	// "2024-03" or "2024-03-01". Shown as-is rather than guessed into a full
	// date, since a month-precision release is a real thing to say.
	ReleaseDate string
	OnDisk      bool
	// Elsewhere says a paired instance keeps it.
	Elsewhere bool
	// PartID is the episode, zero for a release; CategoryID is the TV library an episode is in.
	PartID     int64
	CategoryID int64
	// MediaRef names the episode inside its series, for a link that opens it.
	MediaRef string
	// AirTime is an episode's air moment as Unix seconds, zero when only its date is known.
	AirTime int64
}

// Calendar reads upcoming and recent releases.
type Calendar struct {
	store *store.Store
	// partTypes are the media types whose dated parts the calendar lists; empty is none.
	partTypes []string
}

// NewCalendar builds one over an open library store.
func NewCalendar(opened *store.Store, partTypes []string) Calendar {
	return Calendar{store: opened, partTypes: partTypes}
}

func (c Calendar) partTypesJSON() string {
	encoded, err := json.Marshal(append([]string{}, c.partTypes...))
	if err != nil {
		return "[]"
	}
	return string(encoded)
}

// Entries answers releases from..to inclusive, earliest first, for works something wants or whose artist is monitored; ISO string comparison keeps partial dates in their window.
func (c Calendar) Entries(
	ctx context.Context, from, to string, categoryIDs []int64, pageSize int,
) ([]CalendarEntry, error) {
	encoded, err := json.Marshal(categoryIDs)
	if err != nil {
		return nil, fmt.Errorf("library: calendar categories: %w", err)
	}
	rows, err := librarydb.New(c.store.Read()).ListCalendarEntries(ctx, librarydb.ListCalendarEntriesParams{
		Kind: WorkDateStreet, FromDate: from, ToDate: to, CategoryIds: string(encoded), PageSize: int64(pageSize),
	})
	if err != nil {
		return nil, fmt.Errorf("library: calendar entries %s..%s: %w", from, to, err)
	}
	entries := make([]CalendarEntry, len(rows))
	for i, row := range rows {
		entries[i] = CalendarEntry{
			WorkID: row.ID, Title: row.CanonicalTitle, Artist: row.ArtistName,
			Subtype: row.Subtype.String, ReleaseDate: asString(row.ReleaseDate),
			OnDisk: row.OnDisk, Elsewhere: row.Elsewhere != 0,
		}
	}
	episodes, err := librarydb.New(c.store.Read()).ListCalendarEpisodes(ctx, librarydb.ListCalendarEpisodesParams{
		CategoryIds: string(encoded), MediaTypes: c.partTypesJSON(), FromDate: sql.NullString{String: from, Valid: true}, ToDate: sql.NullString{String: to, Valid: true}, PageSize: int64(pageSize),
	})
	if err != nil {
		return nil, fmt.Errorf("library: calendar episodes %s..%s: %w", from, to, err)
	}
	for _, row := range episodes {
		label, subtype := partLabel(row.MediaRef)
		named := strings.TrimSpace(label + " " + row.Title.String)
		if strings.EqualFold(row.Title.String, label) {
			named = label
		}
		entries = append(entries, CalendarEntry{
			WorkID: row.WorkID, Title: row.CanonicalTitle, Artist: named,
			Subtype: subtype, ReleaseDate: row.Date.String, OnDisk: row.OnDisk, PartID: row.PartID, MediaRef: row.MediaRef, CategoryID: asInt(row.CategoryID), AirTime: row.AvailableAt.Int64,
		})
	}
	if len(episodes) > 0 {
		slices.SortStableFunc(entries, func(a, b CalendarEntry) int { return cmp.Compare(a.ReleaseDate, b.ReleaseDate) })
	}
	return entries, nil
}

var episodeShapedRef = regexp.MustCompile(`^s\d+:e\d+$`)

// partLabel words a part's reference for the calendar: "S02E05" for an episode, "Issue 5" for "issue:5".
func partLabel(mediaRef string) (label, subtype string) {
	if episodeShapedRef.MatchString(mediaRef) {
		season, number := parseSeriesRef(mediaRef)
		return fmt.Sprintf("S%02dE%02d", season, number), "Episode"
	}
	kind, number, found := strings.Cut(mediaRef, ":")
	if !found || kind == "" {
		return mediaRef, "Part"
	}
	subtype = strings.ToUpper(kind[:1]) + kind[1:]
	return subtype + " " + number, subtype
}

func asInt(value any) int64 {
	switch number := value.(type) {
	case int64:
		return number
	case float64:
		return int64(number)
	}
	return 0
}

// asString normalises MIN()'s own any-typed result: sqlc types an aggregate as
// interface{}, and the driver hands back a string for a TEXT column.
func asString(value any) string {
	if text, ok := value.(string); ok {
		return text
	}
	return ""
}

// CalendarDate is how many releases share one date, as precise as the provider gave it.
type CalendarDate struct {
	Date     string
	Releases int64
}

// Dates counts Entries' releases per date, for a view that needs every dot but no titles.
func (c Calendar) Dates(ctx context.Context, from, to string, categoryIDs []int64) ([]CalendarDate, error) {
	encoded, err := json.Marshal(categoryIDs)
	if err != nil {
		return nil, fmt.Errorf("library: calendar categories: %w", err)
	}
	rows, err := librarydb.New(c.store.Read()).CountCalendarDates(ctx, librarydb.CountCalendarDatesParams{
		Kind: WorkDateStreet, FromDate: from, ToDate: to, CategoryIds: string(encoded),
	})
	if err != nil {
		return nil, fmt.Errorf("library: calendar dates %s..%s: %w", from, to, err)
	}
	byDate := map[string]int64{}
	for _, row := range rows {
		byDate[asString(row.ReleaseDate)] += row.Releases
	}
	episodeRows, err := librarydb.New(c.store.Read()).CountCalendarEpisodeDates(ctx, librarydb.CountCalendarEpisodeDatesParams{
		CategoryIds: string(encoded), MediaTypes: c.partTypesJSON(), FromDate: sql.NullString{String: from, Valid: true}, ToDate: sql.NullString{String: to, Valid: true},
	})
	if err != nil {
		return nil, fmt.Errorf("library: calendar episode dates %s..%s: %w", from, to, err)
	}
	for _, row := range episodeRows {
		byDate[row.ReleaseDate.String] += row.Releases
	}
	dates := make([]CalendarDate, 0, len(byDate))
	for date, releases := range byDate {
		dates = append(dates, CalendarDate{Date: date, Releases: releases})
	}
	slices.SortFunc(dates, func(a, b CalendarDate) int { return cmp.Compare(a.Date, b.Date) })
	return dates, nil
}

// OnThisDay answers held works first released on date's month and day in an earlier year.
func (c Calendar) OnThisDay(ctx context.Context, date string, categoryIDs []int64, pageSize int) ([]CalendarEntry, error) {
	encoded, err := json.Marshal(categoryIDs)
	if err != nil {
		return nil, fmt.Errorf("library: calendar categories: %w", err)
	}
	rows, err := librarydb.New(c.store.Read()).ListOnThisDay(ctx, librarydb.ListOnThisDayParams{
		Kind: WorkDateStreet, MonthDay: date[4:], Before: date[:4], CategoryIds: string(encoded), PageSize: int64(pageSize),
	})
	if err != nil {
		return nil, fmt.Errorf("library: released on %s: %w", date, err)
	}
	entries := make([]CalendarEntry, len(rows))
	for i, row := range rows {
		entries[i] = CalendarEntry{WorkID: row.ID, Title: row.CanonicalTitle, Artist: row.ArtistName, Subtype: row.Subtype.String, ReleaseDate: asString(row.ReleaseDate), OnDisk: true}
	}
	return entries, nil
}
