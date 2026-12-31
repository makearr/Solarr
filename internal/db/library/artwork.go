package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// ArtworkCandidate is a work with no recorded cover yet and an id a cover art
// provider can be queried with (section 21.6): a release MBID from
// NeedingArtwork, a release-group MBID from NeedingReleaseGroupArtwork.
type ArtworkCandidate struct {
	WorkID int64
	MBID   string
}

// Artworks is section 21.6's persistence half: which works need cover art and what was fetched; fetching and encoding belong to platform/artwork and providers (ADR-23).
type Artworks struct{ store *store.Store }

// NewArtworks builds the wrapper.
func NewArtworks(opened *store.Store) Artworks { return Artworks{store: opened} }

// artworkKindCover is the only kind this pass populates; poster/backdrop are
// video-shaped and have no source yet.
const artworkKindCover = "cover"

// ArtworkAsk names the cover source a sweep asks; a work it missed after MissedSince (unix seconds) is left out.
type ArtworkAsk struct {
	Source      string
	MissedSince int64
}

// RecordMisses notes that a cover source had nothing for these works, so the sweep skips them until the miss is old.
func (a Artworks) RecordMisses(ctx context.Context, source string, workIDs []int64, missedAt int64) error {
	if len(workIDs) == 0 {
		return nil
	}
	return a.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		for _, workID := range workIDs {
			err := queries.RecordArtworkMiss(ctx, librarydb.RecordArtworkMissParams{SubjectID: workID, Source: source, MissedAt: missedAt})
			if err != nil {
				return fmt.Errorf("library: record artwork miss: %w", err)
			}
		}
		return nil
	})
}

// NeedingArtwork returns up to pageSize works with a usable release MBID and no
// recorded cover, lowest work id first. The result set shrinks as Record
// succeeds, the same no-cursor-needed shape library.PlaceholderEditions uses.
func (a Artworks) NeedingArtwork(ctx context.Context, ask ArtworkAsk, afterWorkID, pageSize int64) ([]ArtworkCandidate, error) {
	rows, err := librarydb.New(a.store.Read()).ListWorksNeedingArtwork(ctx, librarydb.ListWorksNeedingArtworkParams{
		AfterID: afterWorkID, Source: ask.Source, RetryAfter: ask.MissedSince, PageSize: pageSize,
	})
	if err != nil {
		return nil, fmt.Errorf("library: works needing artwork: %w", err)
	}
	candidates := make([]ArtworkCandidate, len(rows))
	for i, row := range rows {
		candidates[i] = ArtworkCandidate{WorkID: row.WorkID, MBID: row.ReleaseMbid}
	}
	return candidates, nil
}

// NeedingReleaseGroupArtwork returns up to pageSize works after afterWorkID
// still without a cover that carry a release-group id.
func (a Artworks) NeedingReleaseGroupArtwork(ctx context.Context, ask ArtworkAsk, afterWorkID, pageSize int64) ([]ArtworkCandidate, error) {
	rows, err := librarydb.New(a.store.Read()).ListWorksNeedingReleaseGroupArtwork(ctx,
		librarydb.ListWorksNeedingReleaseGroupArtworkParams{
			AfterID: afterWorkID, Source: ask.Source, RetryAfter: ask.MissedSince, PageSize: pageSize,
		})
	if err != nil {
		return nil, fmt.Errorf("library: works needing release group artwork: %w", err)
	}
	candidates := make([]ArtworkCandidate, len(rows))
	for i, row := range rows {
		candidates[i] = ArtworkCandidate{WorkID: row.WorkID, MBID: row.ReleaseGroupMbid}
	}
	return candidates, nil
}

// EmbeddedArtworkCandidate is a work still without a cover and one of its
// files, by root folder and path, to read embedded art from.
type EmbeddedArtworkCandidate struct {
	WorkID       int64
	RootFolderID int64
	RelPath      string
}

// NeedingEmbeddedArtwork returns up to pageSize works of the media type after afterWorkID still
// without a cover that have a file recorded by work_file.
func (a Artworks) NeedingEmbeddedArtwork(
	ctx context.Context, mediaType string, ask ArtworkAsk, afterWorkID, pageSize int64,
) ([]EmbeddedArtworkCandidate, error) {
	rows, err := librarydb.New(a.store.Read()).ListWorksNeedingEmbeddedArtwork(ctx,
		librarydb.ListWorksNeedingEmbeddedArtworkParams{
			AfterID: afterWorkID, MediaType: mediaType, Source: ask.Source, RetryAfter: ask.MissedSince, PageSize: pageSize,
		})
	if err != nil {
		return nil, fmt.Errorf("library: works needing embedded artwork: %w", err)
	}
	candidates := make([]EmbeddedArtworkCandidate, len(rows))
	for i, row := range rows {
		candidates[i] = EmbeddedArtworkCandidate{WorkID: row.WorkID, RootFolderID: row.RootFolderID, RelPath: row.RelPath}
	}
	return candidates, nil
}

// ArtworkFiles answers up to limit of a work's present files, in path order.
func (a Artworks) ArtworkFiles(ctx context.Context, workID, limit int64) ([]EmbeddedArtworkCandidate, error) {
	rows, err := librarydb.New(a.store.Read()).ListWorkArtworkFiles(ctx, librarydb.ListWorkArtworkFilesParams{WorkID: workID, RowLimit: limit})
	if err != nil {
		return nil, fmt.Errorf("library: files of work %d: %w", workID, err)
	}
	files := make([]EmbeddedArtworkCandidate, len(rows))
	for i, row := range rows {
		files[i] = EmbeddedArtworkCandidate{WorkID: row.WorkID, RootFolderID: row.RootFolderID, RelPath: row.RelPath}
	}
	return files, nil
}

// FolderHoldsOtherWork says whether another work has a file below the folder.
func (a Artworks) FolderHoldsOtherWork(ctx context.Context, rootFolderID int64, folder string, workID int64) (bool, error) {
	// '0' follows '/', so the two bounds hold exactly the paths below the folder.
	shared, err := librarydb.New(a.store.Read()).FolderHoldsOtherWork(ctx, librarydb.FolderHoldsOtherWorkParams{
		RootFolderID: rootFolderID, FromPath: folder + "/", ToPath: folder + "0", WorkID: workID,
	})
	if err != nil {
		return false, fmt.Errorf("library: folder %q shared: %w", folder, err)
	}
	return shared != 0, nil
}

// EmbeddedArtworkFile answers the file a work's picture is taken from inside, the one NeedingEmbeddedArtwork names; false without a file.
func (a Artworks) EmbeddedArtworkFile(ctx context.Context, workID int64) (EmbeddedArtworkCandidate, bool, error) {
	row, err := librarydb.New(a.store.Read()).GetWorkEmbeddedArtworkFile(ctx, workID)
	if errors.Is(err, sql.ErrNoRows) {
		return EmbeddedArtworkCandidate{}, false, nil
	}
	if err != nil {
		return EmbeddedArtworkCandidate{}, false, fmt.Errorf("library: embedded artwork file of work %d: %w", workID, err)
	}
	return EmbeddedArtworkCandidate{WorkID: row.WorkID, RootFolderID: row.RootFolderID, RelPath: row.RelPath}, true, nil
}

// PersonArtworkCandidate is a person with a MusicBrainz artist id to look an
// image up by, and no recorded image yet.
type PersonArtworkCandidate struct {
	PersonID   int64
	ArtistMBID string
}

// PeopleNeedingArtwork returns credited people with a MusicBrainz id and no image, lowest id first: NeedingArtwork for people, which never had that sweep.
func (a Artworks) PeopleNeedingArtwork(ctx context.Context, afterPersonID, pageSize, absentAfter int64) ([]PersonArtworkCandidate, error) {
	rows, err := librarydb.New(a.store.Read()).ListPeopleNeedingArtwork(ctx, librarydb.ListPeopleNeedingArtworkParams{
		AfterID: afterPersonID, PageSize: pageSize, AbsentAfter: absentAfter,
	})
	if err != nil {
		return nil, fmt.Errorf("library: people needing artwork: %w", err)
	}
	candidates := make([]PersonArtworkCandidate, len(rows))
	for i, row := range rows {
		candidates[i] = PersonArtworkCandidate{PersonID: row.PersonID, ArtistMBID: row.ArtistMbid}
	}
	return candidates, nil
}

// WorkArtwork is what serving a cover needs: the cache key, the roots for ADR-27 visibility without a full detail fetch, and the primary artist for the artist-image fallback.
type WorkArtwork struct {
	CacheKey      string
	Found         bool
	RootFolderIDs []int64
	// CategoryIDs are the categories wanting this work, the other half of
	// ADR-27 visibility: a wanted album with no files has no root folder.
	CategoryIDs  []int64
	LeadPersonID *int64
	// SourceURL is the provider address the cover was made from, empty when it came from a file.
	SourceURL string
}

// GetForWork answers a work's recorded cover art, if any. Found is false (not
// an error) when the work has no cover recorded yet -- the common case for a
// work still waiting on ArtworkJob, not a failure.
func (a Artworks) GetForWork(ctx context.Context, workID int64) (WorkArtwork, error) {
	queries := librarydb.New(a.store.Read())
	rootFolderIDs, err := queries.ListRootFoldersForWork(ctx, workID)
	if err != nil {
		return WorkArtwork{}, fmt.Errorf("library: root folders for work %d: %w", workID, err)
	}

	desired, err := queries.ListDesiredItemsForWork(ctx, workID)
	if err != nil {
		return WorkArtwork{}, fmt.Errorf("library: desired items for work %d: %w", workID, err)
	}
	categoryIDs := make([]int64, 0, len(desired))
	for _, item := range desired {
		if !slices.Contains(categoryIDs, item.CategoryID) {
			categoryIDs = append(categoryIDs, item.CategoryID)
		}
	}

	var primaryArtistID *int64
	if work, err := queries.GetWork(ctx, workID); err == nil && work.LeadPersonID.Valid {
		primaryArtistID = &work.LeadPersonID.Int64
	}

	found := WorkArtwork{RootFolderIDs: rootFolderIDs, CategoryIDs: categoryIDs, LeadPersonID: primaryArtistID}
	cacheKey, err := queries.GetArtwork(ctx, librarydb.GetArtworkParams{
		SubjectType: "work", SubjectID: workID, Kind: artworkKindCover,
	})
	if errors.Is(err, sql.ErrNoRows) {
		return found, nil
	}
	if err != nil {
		return WorkArtwork{}, fmt.Errorf("library: artwork for work %d: %w", workID, err)
	}
	found.CacheKey, found.Found = cacheKey, true
	found.SourceURL = a.sourceOf(ctx, queries, "work", workID)
	return found, nil
}

// sourceOf is where the stored cover came from; empty when the row has no address or it cannot be read, which only costs the full-size view.
func (a Artworks) sourceOf(ctx context.Context, queries *librarydb.Queries, subject string, id int64) string {
	source, err := queries.GetArtworkSource(ctx, librarydb.GetArtworkSourceParams{SubjectType: subject, SubjectID: id, Kind: artworkKindCover})
	if err != nil {
		return ""
	}
	return source
}

// Record upserts the cover art row for a work (ADR-2: the row is persistent, the
// cache/images/ bytes behind cacheKey are disposable and rebuild from sourceURL).
func (a Artworks) Record(
	ctx context.Context, workID int64, sourceURL, cacheKey string, width, height int, fetchedAt int64,
) error {
	return a.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		return librarydb.New(tx).UpsertArtwork(ctx, librarydb.UpsertArtworkParams{
			SubjectType: "work",
			SubjectID:   workID,
			Kind:        artworkKindCover,
			SourceUrl:   sql.NullString{String: sourceURL, Valid: sourceURL != ""},
			CacheKey:    cacheKey,
			Width:       sql.NullInt64{Int64: int64(width), Valid: width > 0},
			Height:      sql.NullInt64{Int64: int64(height), Valid: height > 0},
			FetchedAt:   sql.NullInt64{Int64: fetchedAt, Valid: true},
		})
	})
}

// PersonArtwork is the cache key of a person's image; no RootFolderIDs, since a person is a shared entity (ADR-54).
type PersonArtwork struct {
	CacheKey string
	Found    bool
	// SourceURL is the provider address the image was made from, empty when it has none.
	SourceURL string
}

// GetForPerson answers a person's image; Found is false both when nobody looked and when the look found nothing (empty cache_key marker).
func (a Artworks) GetForPerson(ctx context.Context, personID int64) (PersonArtwork, error) {
	cacheKey, err := librarydb.New(a.store.Read()).GetArtwork(ctx, librarydb.GetArtworkParams{
		SubjectType: "person", SubjectID: personID, Kind: artworkKindCover,
	})
	if errors.Is(err, sql.ErrNoRows) {
		return PersonArtwork{}, nil
	}
	if err != nil {
		return PersonArtwork{}, fmt.Errorf("library: artwork for person %d: %w", personID, err)
	}
	if cacheKey == "" {
		return PersonArtwork{}, nil
	}
	return PersonArtwork{CacheKey: cacheKey, Found: true, SourceURL: a.sourceOf(ctx, librarydb.New(a.store.Read()), "person", personID)}, nil
}

// RecordPersonArtworkAbsent stores an empty cache_key row so the backfill stops re-asking about the same people, each retry costing a rate-limited MusicBrainz lookup.
func (a Artworks) RecordPersonArtworkAbsent(ctx context.Context, personID, checkedAt int64) error {
	return a.RecordForPerson(ctx, personID, "", "", 0, 0, checkedAt)
}

// RecordForPerson upserts the cover art row for a person -- Record's own
// twin, subject_type="person" instead of "work".
func (a Artworks) RecordForPerson(
	ctx context.Context, personID int64, sourceURL, cacheKey string, width, height int, fetchedAt int64,
) error {
	return a.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		return librarydb.New(tx).UpsertArtwork(ctx, librarydb.UpsertArtworkParams{
			SubjectType: "person",
			SubjectID:   personID,
			Kind:        artworkKindCover,
			SourceUrl:   sql.NullString{String: sourceURL, Valid: sourceURL != ""},
			CacheKey:    cacheKey,
			Width:       sql.NullInt64{Int64: int64(width), Valid: width > 0},
			Height:      sql.NullInt64{Int64: int64(height), Valid: height > 0},
			FetchedAt:   sql.NullInt64{Int64: fetchedAt, Valid: true},
		})
	})
}

// WorkMBIDs are the MusicBrainz ids a work's cover is looked up by.
type WorkMBIDs struct {
	ReleaseGroup string
	Releases     []string
	// Title and Artist are the work's own names, for providers that search by them.
	Title, Artist string
	// Barcode is the first release barcode any edition carries.
	Barcode string
}

// MBIDsForWork answers the release group and up to six releases of a work, either may be absent.
func (a Artworks) MBIDsForWork(ctx context.Context, workID int64) (WorkMBIDs, error) {
	queries := librarydb.New(a.store.Read())
	releaseGroup, err := queries.GetWorkReleaseGroupMBID(ctx, workID)
	if err != nil {
		return WorkMBIDs{}, fmt.Errorf("library: release group of work %d: %w", workID, err)
	}
	releases, err := queries.ListWorkReleaseMBIDs(ctx, workID)
	if err != nil {
		return WorkMBIDs{}, fmt.Errorf("library: releases of work %d: %w", workID, err)
	}
	found := WorkMBIDs{ReleaseGroup: releaseGroup, Releases: releases}
	if barcode, err := queries.GetWorkBarcode(ctx, workID); err == nil {
		found.Barcode = barcode
	}
	if work, err := queries.GetWork(ctx, workID); err == nil {
		found.Title = work.CanonicalTitle
		if work.LeadPersonID.Valid {
			if person, err := queries.GetPerson(ctx, work.LeadPersonID.Int64); err == nil {
				found.Artist = person.Name
			}
		}
	}
	return found, nil
}

// ArtistMBID answers a person's MusicBrainz artist id, empty when it has none.
func (a Artworks) ArtistMBID(ctx context.Context, personID int64) (string, error) {
	mbid, err := librarydb.New(a.store.Read()).GetPersonArtistMBID(ctx, personID)
	if err != nil {
		return "", fmt.Errorf("library: artist id of person %d: %w", personID, err)
	}
	return mbid, nil
}

// ArtworkSubject is a work or a person whose recorded picture came from an address.
type ArtworkSubject struct {
	Type string
	ID   int64
}

// SubjectsBySource lists the works and people whose recorded picture was downloaded from the address.
func (a Artworks) SubjectsBySource(ctx context.Context, address string) ([]ArtworkSubject, error) {
	rows, err := librarydb.New(a.store.Read()).ListArtworkSubjectsBySource(ctx, sql.NullString{String: address, Valid: true})
	if err != nil {
		return nil, fmt.Errorf("library: artwork by source: %w", err)
	}
	subjects := make([]ArtworkSubject, len(rows))
	for i, row := range rows {
		subjects[i] = ArtworkSubject{Type: row.SubjectType, ID: row.SubjectID}
	}
	return subjects, nil
}

// SourceOf answers the address a work's or person's recorded picture was downloaded from; empty when it has none or none is recorded.
func (a Artworks) SourceOf(ctx context.Context, subjectType string, subjectID int64) (string, error) {
	source, err := librarydb.New(a.store.Read()).GetArtworkSource(ctx, librarydb.GetArtworkSourceParams{SubjectType: subjectType, SubjectID: subjectID, Kind: artworkKindCover})
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("library: artwork source: %w", err)
	}
	return source, nil
}

// CurrentSource answers where the picture in use came from, whatever kind of work or person it is: the address its
// artwork was downloaded from, else the address its provider named (a poster, a performer's portrait); empty when unknown.
func (a Artworks) CurrentSource(ctx context.Context, subjectType string, subjectID int64) (string, error) {
	source, err := a.SourceOf(ctx, subjectType, subjectID)
	if err != nil || source != "" {
		return source, err
	}
	queries := librarydb.New(a.store.Read())
	if subjectType == "person" {
		address, err := queries.GetPersonImageURL(ctx, subjectID)
		if errors.Is(err, sql.ErrNoRows) {
			return "", nil
		}
		return address, err
	}
	values, err := queries.ListWorkImageFields(ctx, subjectID)
	if err != nil {
		return "", fmt.Errorf("library: work images: %w", err)
	}
	for _, value := range values {
		var images []struct{ Kind, URL string }
		if json.Unmarshal([]byte(value.String), &images) != nil {
			continue
		}
		for _, image := range images {
			if image.Kind == "poster" && image.URL != "" {
				return image.URL, nil
			}
		}
	}
	return "", nil
}

// PersonImages lists every picture address stored for a person: the one a provider named, then the ones providers listed.
func (a Artworks) PersonImages(ctx context.Context, personID int64) ([]string, error) {
	queries := librarydb.New(a.store.Read())
	var addresses []string
	if head, err := queries.GetPersonImageURL(ctx, personID); err == nil && head != "" {
		addresses = append(addresses, head)
	}
	encoded, err := queries.GetPersonImageList(ctx, personID)
	if errors.Is(err, sql.ErrNoRows) {
		return addresses, nil
	}
	if err != nil {
		return nil, fmt.Errorf("library: person pictures: %w", err)
	}
	var listed []string
	// A malformed list is a person without one: the portrait still stands.
	_ = json.Unmarshal([]byte(encoded), &listed)
	for _, address := range listed {
		if address != "" && !slices.Contains(addresses, address) {
			addresses = append(addresses, address)
		}
	}
	return addresses, nil
}

// PersonWithUnfetchedImage is a credited person of music who has a picture address and no picture yet.
type PersonWithUnfetchedImage struct {
	PersonID int64
	ImageURL string
}

// MusicPeopleWithUnfetchedImage lists them after an id, lowest first.
func (a Artworks) MusicPeopleWithUnfetchedImage(ctx context.Context, afterID, pageSize int64) ([]PersonWithUnfetchedImage, error) {
	rows, err := librarydb.New(a.store.Read()).ListMusicPeopleWithUnfetchedImage(ctx, librarydb.ListMusicPeopleWithUnfetchedImageParams{AfterID: afterID, PageSize: pageSize})
	if err != nil {
		return nil, fmt.Errorf("library: people with an unfetched picture: %w", err)
	}
	out := make([]PersonWithUnfetchedImage, len(rows))
	for i, row := range rows {
		out[i] = PersonWithUnfetchedImage{PersonID: row.ID, ImageURL: row.ImageUrl}
	}
	return out, nil
}

// KeepPersonImageAddress records the address a person's picture comes from when none is kept, so a failed fetch is tried again.
func (a Artworks) KeepPersonImageAddress(ctx context.Context, personID int64, address string) error {
	return a.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		return librarydb.New(tx).SetPersonImageAddress(ctx, librarydb.SetPersonImageAddressParams{ImageUrl: address, ID: personID})
	})
}
