package library

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
	"github.com/makearr/Solarr/internal/identify/findings"
)

// seriesPartChunk keeps each write transaction under the bulk-write budget (ADR-3); a part is several statements.
const seriesPartChunk = 60

// ExternalIDWrite is one provider id of a work, with how sure the provider is of the mapping.
type ExternalIDWrite struct {
	Provider, ExternalID string
	Confidence           float64
}

// AltNumberWrite is a part's number under another scheme: scene, absolute, dvd, tmdb (ADR-41).
type AltNumberWrite struct{ Scheme, Provider, Ref string }

// The scene's numbers of an episode (TheXEM): Ref is a media ref ("s02:e05") for AltSchemeScene, a number for the other.
const (
	AltSchemeScene         = "scene"
	AltSchemeSceneAbsolute = "scene_absolute"
	// An episode's place in another ordering of its source, stored only where it differs: the prefix and the ordering's key.
	AltSchemeOrderPrefix = "order:"
)

// SeriesPartWrite is one episode as the module sees it; MonitoredIfNew applies only to a part this call creates.
type SeriesPartWrite struct {
	MediaRef, SortKey, Title string
	// Local marks a part made from a file's own claim, not listed by a provider; a provider's write clears the mark.
	Local                               bool
	RuntimeMs                           *int64
	Date                                string
	AvailableAt                         *int64
	AvailableConfidence, AvailableBasis string
	// AvailableGrace is the wait after its time or date, stamped from the settings; nil takes its confidence's default.
	AvailableGrace *time.Duration
	MonitoredIfNew bool
	AltNumbers     []AltNumberWrite
	// ReplaceAltProviders are the providers whose stored numbers of the part this write replaces rather than adds to.
	ReplaceAltProviders []string
	ExternalIDs         []ExternalIDWrite
	// AltTitles are the title in other languages; a write replaces what the same provider stored before.
	AltTitles []PartTitleWrite
	// Rating is the episode's own score, 0 to 10, with its vote count; zero Rating leaves what is stored.
	Rating float64
	Votes  int64
}

// PartTitleWrite is one episode title in one language.
type PartTitleWrite struct{ Language, Title string }

// altTitleProvider labels the part titles a series refresh writes.
const altTitleProvider = "tmdb"

// SeriesFieldWrite is one provider's value of a field, kept beside the others for the field-level merge (ADR-8).
type SeriesFieldWrite struct{ Field, Provider, Value string }

// SeriesDateWrite is a typed work date such as first_aired.
type SeriesDateWrite struct{ Kind, Date, Source string }

// SeriesRatingWrite is one provider's score, normalised to 0..10.
type SeriesRatingWrite struct {
	Provider string
	Score    float64
	Votes    int64
}

// SeriesCreditWrite is one person's credit on the series; PartRef scopes it to one episode, empty for the whole run.
// ExternalIDs are the person's further provider ids, linked only where no other person holds them.
type SeriesCreditWrite struct {
	Provider, ExternalID, Name, ImageURL string
	Role, Character                      string
	Ord                                  int
	PartRef                              string
	ExternalIDs                          []ExternalIDWrite
	// SortName is how the person is filed, empty to keep what they have; one a source or a person gave them wins.
	SortName string
}

// SeriesNetworkWrite is a further network or streamer the series airs on.
type SeriesNetworkWrite struct {
	Name, Country, Provider, ExternalID, LogoURL string
	Aliases                                      []string
}

// ErrWorkGone is a refresh of a work that was removed meanwhile; there is nothing to write.
var ErrWorkGone = errors.New("library: the work was removed")

// SeriesWrite is everything a series refresh stores. Naming and persistence only: what the values mean is the
// TV module's business (ADR-23).
type SeriesWrite struct {
	Work             WorkIdentity
	Year             *int64
	OriginalLanguage string
	RuntimeMs        *int64
	Description      string
	// RefreshOf is the work a refresh reads again: the write never creates, and answers ErrWorkGone when that work is removed.
	RefreshOf int64
	// IDs lists every provider id; the first one already in the library decides which work this is.
	IDs         []ExternalIDWrite
	Aliases     []string
	AliasSource string
	Fields      []SeriesFieldWrite
	Genres      []string
	GenreSource string
	// GenreTree is the tag tree the genres are mapped onto, the media type's.
	GenreTree string
	// KnownGenresOnly drops a genre the tree does not hold rather than making it a tag: a provider of free keywords.
	KnownGenresOnly bool
	Network         string
	NetworkCountry  string
	// OrganisationKind is what Network and MoreNetworks are: a TV "network" (the default), a movie "studio".
	OrganisationKind string
	Dates            []SeriesDateWrite
	Rating           *SeriesRatingWrite
	// MoreRatings are further providers' scores of the work, stored beside Rating.
	MoreRatings   []SeriesRatingWrite
	Certification string
	// CertificationSystem names the scheme Certification is in: "tv" (the default) or "movie".
	CertificationSystem string
	// CertificationAge is the youngest age Certification admits, -1 when the type cannot read it.
	CertificationAge int64
	// MoreNetworks are linked beside Network, which stays the primary one; one that names it adds its id and logo.
	MoreNetworks []SeriesNetworkWrite
	Keywords     []string
	Credits      []SeriesCreditWrite
	Parts        []SeriesPartWrite
	// LeadRole is the credit role the work is listed under (a movie's director); empty lists it under no one.
	LeadRole string
	// Franchise is the collection a provider says the work belongs to (a movie's franchise); nil leaves it as it is.
	Franchise *SeriesFranchiseWrite
	// Mark says whether the merge behind the write rests on local providers only (D1); the zero value leaves it.
	Mark MetadataMark
	// Force writes in full although the provider's answer is what the last write stored (a person asked for a refresh).
	Force bool
}

// MetadataMark is what a write says of a work's provisional mark, work_classification kind metadata_state.
type MetadataMark int

const (
	// MarkKept leaves the mark as it is: a write that is not a metadata merge (parts only).
	MarkKept MetadataMark = iota
	// MarkProvisional sets it: only a media server of the person's own answered.
	MarkProvisional
	// MarkSettled clears it: another provider answered.
	MarkSettled
)

// MarkOf is the mark of a merge, provisional when only local providers answered.
func MarkOf(provisional bool) MetadataMark {
	if provisional {
		return MarkProvisional
	}
	return MarkSettled
}

const (
	// MetadataStateKind is the work_classification kind holding the provisional mark.
	MetadataStateKind   = "metadata_state"
	metadataProvisional = "provisional"
)

// seriesWriteVersion changes whenever Upsert stores something it did not before, so the next refresh writes in full.
const seriesWriteVersion = 1

// digest identifies what a write stores; Force is not part of it.
func (w SeriesWrite) digest() ([]byte, error) {
	w.Force = false
	encoded, err := json.Marshal(struct {
		Version int
		Write   SeriesWrite
	}{seriesWriteVersion, w})
	if err != nil {
		return nil, fmt.Errorf("library: encode series write: %w", err)
	}
	sum := sha256.Sum256(encoded)
	return sum[:], nil
}

// SeriesFranchiseWrite names a franchise by the provider's id for it.
type SeriesFranchiseWrite struct {
	Provider, ExternalID, Name, PosterURL string
	// Description and Author are what a provider says of the series itself; empty leaves what is stored.
	Description, Author string
	// ExtraIDs are further ids the series is known by (a podcast's directory id and feed address).
	ExtraIDs []ExternalIDWrite
}

func (w SeriesWrite) organisationKind() string { return orDefault(w.OrganisationKind, "network") }

// SeriesResult reports what a refresh did.
type SeriesResult struct {
	WorkID       int64
	Created      bool
	PartsCreated int
	PartsUpdated int
	// PartIDs maps media_ref to work_part.id for every part written.
	PartIDs map[string]int64
	// IDsSkipped counts provider ids another work already owns; they are left with their owner, never stolen.
	IDsSkipped int
}

// Series writes TV works, their episodes and provider metadata.
type Series struct{ store *store.Store }

// NewSeries builds it over an open library store.
func NewSeries(opened *store.Store) Series { return Series{store: opened} }

// Upsert finds the work any of the series' ids already names, or creates one, then writes its metadata and parts. A
// refresh never changes monitoring, never removes a part and never overwrites a manual field.
func (s Series) Upsert(ctx context.Context, at time.Time, write SeriesWrite) (SeriesResult, error) {
	result, err := s.upsert(ctx, at, write)
	// A later chunk of the write failing because the work vanished under it is the same answer as finding it gone first.
	if err != nil && write.RefreshOf != 0 && !errors.Is(err, ErrWorkGone) && workGone(ctx, s.store, write.RefreshOf) {
		return SeriesResult{}, ErrWorkGone
	}
	return result, err
}

func (s Series) upsert(ctx context.Context, at time.Time, write SeriesWrite) (SeriesResult, error) {
	var result SeriesResult
	digest, err := write.digest()
	if err != nil {
		return SeriesResult{}, err
	}
	unchanged, folded := false, false
	err = s.store.Write(ctx, store.PrioNormal, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		workID, created, skipped, err := upsertSeriesWork(ctx, queries, at, write)
		if err != nil {
			return err
		}
		result = SeriesResult{WorkID: workID, Created: created, IDsSkipped: skipped, PartIDs: map[string]int64{}}
		if stored, err := queries.GetWorkWriteDigest(ctx, workID); !write.Force && err == nil && bytes.Equal(stored, digest) {
			unchanged = true
			// The work counts as refreshed: the sweep orders by this stamp.
			return queries.UpdateWorkTimestamp(ctx, librarydb.UpdateWorkTimestampParams{UpdatedAt: at.Unix(), ID: workID})
		}
		if folded, err = foldedRecord(ctx, queries, workID, write.IDs); err != nil {
			return err
		}
		if folded {
			return addSeriesRecord(ctx, queries, at, workID, write)
		}
		if write.RefreshOf != 0 {
			if held, err := holdsRename(ctx, queries, at.Unix(), workID, write); err != nil || held {
				unchanged = held
				if err != nil {
					return err
				}
				return queries.UpdateWorkTimestamp(ctx, librarydb.UpdateWorkTimestampParams{UpdatedAt: at.Unix(), ID: workID})
			}
		}
		return writeSeriesMetadata(ctx, queries, at, workID, write)
	})
	if err != nil {
		return SeriesResult{}, err
	}
	if unchanged {
		return s.unchangedResult(ctx, result)
	}

	existing, err := s.existingPartRefs(ctx, result.WorkID)
	if err != nil {
		return SeriesResult{}, err
	}
	for start := 0; start < len(write.Parts); start += seriesPartChunk {
		chunk := write.Parts[start:min(start+seriesPartChunk, len(write.Parts))]
		err := s.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
			queries := librarydb.New(tx)
			for _, part := range chunk {
				id, err := upsertSeriesPart(ctx, queries, result.WorkID, part)
				if err != nil {
					return err
				}
				result.PartIDs[part.MediaRef] = id
			}
			return nil
		})
		if err != nil {
			return SeriesResult{}, fmt.Errorf("library: write series parts: %w", err)
		}
	}
	for _, part := range write.Parts {
		if existing[part.MediaRef] {
			result.PartsUpdated++
		} else {
			result.PartsCreated++
		}
	}
	if err := s.writeCredits(ctx, at, result.WorkID, result.PartIDs, write.Credits, folded); err != nil {
		return SeriesResult{}, err
	}
	if write.LeadRole != "" {
		err := s.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
			return librarydb.New(tx).SetWorkLeadFromRole(ctx, librarydb.SetWorkLeadFromRoleParams{WorkID: result.WorkID, Role: write.LeadRole})
		})
		if err != nil {
			return SeriesResult{}, fmt.Errorf("library: set lead of work %d: %w", result.WorkID, err)
		}
	}
	err = s.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		return librarydb.New(tx).SetWorkWriteDigest(ctx, librarydb.SetWorkWriteDigestParams{WorkID: result.WorkID, Digest: digest, WrittenAt: at.Unix()})
	})
	if err != nil {
		return SeriesResult{}, fmt.Errorf("library: store write digest of work %d: %w", result.WorkID, err)
	}
	return result, nil
}

// unchangedResult is the result of a write that stored nothing: the parts are the ones already there.
func (s Series) unchangedResult(ctx context.Context, result SeriesResult) (SeriesResult, error) {
	rows, err := librarydb.New(s.store.Read()).ListWorkPartRefs(ctx, result.WorkID)
	if err != nil {
		return SeriesResult{}, fmt.Errorf("library: list parts: %w", err)
	}
	for _, row := range rows {
		result.PartIDs[row.MediaRef] = row.ID
	}
	return result, nil
}

func (s Series) existingPartRefs(ctx context.Context, workID int64) (map[string]bool, error) {
	rows, err := librarydb.New(s.store.Read()).ListWorkPartRefs(ctx, workID)
	if err != nil {
		return nil, fmt.Errorf("library: list parts: %w", err)
	}
	refs := make(map[string]bool, len(rows))
	for _, row := range rows {
		refs[row.MediaRef] = true
	}
	return refs, nil
}

func upsertSeriesWork(ctx context.Context, queries *librarydb.Queries, at time.Time, write SeriesWrite) (workID int64, created bool, skipped int, err error) {
	if write.RefreshOf != 0 {
		if _, err := queries.GetWork(ctx, write.RefreshOf); errors.Is(err, sql.ErrNoRows) {
			return 0, false, 0, ErrWorkGone
		} else if err != nil {
			return 0, false, 0, fmt.Errorf("library: look up work %d: %w", write.RefreshOf, err)
		}
	}
	for _, id := range write.IDs {
		found, err := queries.GetWorkOfTypeByExternalID(ctx, librarydb.GetWorkOfTypeByExternalIDParams{
			Provider: id.Provider, ExternalID: id.ExternalID, MediaType: write.Work.MediaType,
		})
		if err == nil {
			conflict, err := holdsOtherID(ctx, queries, found.ID, write.IDs[0])
			if err != nil {
				return 0, false, 0, err
			}
			if conflict {
				continue
			}
			workID = found.ID
			break
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return 0, false, 0, fmt.Errorf("library: look up work %s:%s: %w", id.Provider, id.ExternalID, err)
		}
	}
	if workID == 0 && write.RefreshOf != 0 {
		workID = write.RefreshOf
	}
	if workID == 0 {
		row, err := queries.CreateWork(ctx, librarydb.CreateWorkParams{
			MediaType: write.Work.MediaType, CanonicalTitle: write.Work.CanonicalTitle, SortTitle: write.Work.SortTitle,
			OriginalLanguage: languageCode(write.OriginalLanguage), Year: nullInt64(write.Year), RuntimeMs: nullInt64(write.RuntimeMs),
			AddedAt: at.Unix(), UpdatedAt: at.Unix(),
		})
		if err != nil {
			return 0, false, 0, fmt.Errorf("library: create series work: %w", err)
		}
		if err := noteMade(ctx, queries, PlacingMadeWork, row.ID, row.ID); err != nil {
			return 0, false, 0, fmt.Errorf("library: create series work: %w", err)
		}
		workID, created = row.ID, true
	}
	if write.Work.Subtype != "" {
		if err := queries.UpdateWorkSubtypeIfNull(ctx, librarydb.UpdateWorkSubtypeIfNullParams{Subtype: nullString(write.Work.Subtype), UpdatedAt: at.Unix(), ID: workID}); err != nil {
			return 0, false, 0, fmt.Errorf("library: set work subtype: %w", err)
		}
	}

	for _, id := range write.IDs {
		owner, err := queries.GetWorkByExternalID(ctx, librarydb.GetWorkByExternalIDParams{Provider: id.Provider, ExternalID: id.ExternalID})
		switch {
		case err == nil && owner.ID != workID:
			skipped++
			continue
		case err != nil && !errors.Is(err, sql.ErrNoRows):
			return 0, false, 0, fmt.Errorf("library: look up work %s:%s: %w", id.Provider, id.ExternalID, err)
		}
		// Linking a merged record's id afresh would make it the work's own again.
		merged, err := mergedID(ctx, queries, workID, id)
		if err != nil {
			return 0, false, 0, err
		}
		if merged {
			continue
		}
		confidence := id.Confidence
		if confidence == 0 {
			confidence = 1
		}
		if err := queries.LinkWorkExternalID(ctx, librarydb.LinkWorkExternalIDParams{
			Provider: id.Provider, ExternalID: id.ExternalID, WorkID: workID, Confidence: confidence, FirstSeenAt: at.Unix(),
		}); err != nil {
			return 0, false, 0, fmt.Errorf("library: link work id: %w", err)
		}
	}
	return workID, created, skipped, nil
}

// holdsOtherID is a work that already carries ids of the anchor's provider, none of them the anchor: a second id of another
// provider must not fold two series into one (a wrong cross-reference once joined a show to its sequel).
func holdsOtherID(ctx context.Context, queries *librarydb.Queries, workID int64, anchor ExternalIDWrite) (bool, error) {
	held, err := queries.ListWorkExternalIDs(ctx, workID)
	if err != nil {
		return false, fmt.Errorf("library: read work ids: %w", err)
	}
	other := false
	for _, id := range held {
		if id.Provider != anchor.Provider {
			continue
		}
		if id.ExternalID == anchor.ExternalID {
			return false, nil
		}
		other = true
	}
	return other, nil
}

// foldedRecord says the write reads a record merged into the work: another id of its first provider is the work's own,
// or every id the work knows it by is a lesser one beside a surer id it does not name.
func foldedRecord(ctx context.Context, queries *librarydb.Queries, workID int64, ids []ExternalIDWrite) (bool, error) {
	if len(ids) == 0 {
		return false, nil
	}
	held, err := queries.ListWorkExternalIDs(ctx, workID)
	if err != nil {
		return false, fmt.Errorf("library: read work ids: %w", err)
	}
	own, best := 0.0, 0.0
	named, surer := 0.0, 0.0
	for _, id := range held {
		if id.Provider == ids[0].Provider {
			if id.ExternalID == ids[0].ExternalID {
				own = id.Confidence
			} else {
				best = max(best, id.Confidence)
			}
		}
		switch {
		case slices.ContainsFunc(ids, func(write ExternalIDWrite) bool {
			return write.Provider == id.Provider && write.ExternalID == id.ExternalID
		}):
			named = max(named, id.Confidence)
		// A folder's own name for a work says nothing about which record is its own.
		case !strings.HasPrefix(id.Provider, "local:"):
			surer = max(surer, id.Confidence)
		}
	}
	return own > 0 && best > own || named > 0 && named <= aliasConfidence && surer > aliasConfidence, nil
}

// mergedID says an id the work holds as a lesser one beside a surer one: a merge left it there.
func mergedID(ctx context.Context, queries *librarydb.Queries, workID int64, id ExternalIDWrite) (bool, error) {
	held, err := queries.ListWorkExternalIDs(ctx, workID)
	if err != nil {
		return false, fmt.Errorf("library: read work ids: %w", err)
	}
	lesser, surer := false, false
	for _, other := range held {
		switch {
		case other.Provider == id.Provider && other.ExternalID == id.ExternalID:
			lesser = other.Confidence <= aliasConfidence
		case !strings.HasPrefix(other.Provider, "local:"):
			surer = surer || other.Confidence > aliasConfidence
		}
	}
	return lesser && surer, nil
}

// addSeriesRecord adds what a folded record names and replaces nothing of the work's own.
func addSeriesRecord(ctx context.Context, queries *librarydb.Queries, at time.Time, workID int64, write SeriesWrite) error {
	manual, err := queries.CountWorkFieldManual(ctx, librarydb.CountWorkFieldManualParams{WorkID: workID, Field: "description"})
	if err != nil {
		return fmt.Errorf("library: read manual description: %w", err)
	}
	if manual > 0 {
		write.Description = ""
	}
	if err := queries.FillWorkSeriesDetails(ctx, librarydb.FillWorkSeriesDetailsParams{
		OriginalLanguage: languageCode(write.OriginalLanguage), Year: nullInt64(write.Year), RuntimeMs: nullInt64(write.RuntimeMs),
		Description: nullString(write.Description), UpdatedAt: at.Unix(), ID: workID,
	}); err != nil {
		return fmt.Errorf("library: fill series details: %w", err)
	}
	if err := assignGenres(ctx, queries, workID, write.GenreTree, write.GenreSource, write.Genres, write.KnownGenresOnly); err != nil {
		return err
	}
	return writeSeriesKeywords(ctx, queries, workID, write)
}

func writeSeriesMetadata(ctx context.Context, queries *librarydb.Queries, at time.Time, workID int64, write SeriesWrite) error {
	manualTitle, err := queries.CountWorkFieldManual(ctx, librarydb.CountWorkFieldManualParams{WorkID: workID, Field: "title"})
	if err != nil {
		return fmt.Errorf("library: read manual title: %w", err)
	}
	if manualTitle == 0 && write.Work.CanonicalTitle != "" {
		if err := queries.SetWorkTitle(ctx, librarydb.SetWorkTitleParams{
			CanonicalTitle: write.Work.CanonicalTitle, SortTitle: write.Work.SortTitle, UpdatedAt: at.Unix(), ID: workID,
		}); err != nil {
			return fmt.Errorf("library: set series title: %w", err)
		}
	}
	if err := writeMetadataMark(ctx, queries, workID, write.Mark); err != nil {
		return err
	}
	var corrected *int64
	if write.RefreshOf != 0 {
		manualYear, err := queries.CountWorkFieldManual(ctx, librarydb.CountWorkFieldManualParams{WorkID: workID, Field: "year"})
		if err != nil {
			return fmt.Errorf("library: read manual year: %w", err)
		}
		if manualYear == 0 {
			corrected = write.Year
		}
	}
	manualDescription, err := queries.CountWorkFieldManual(ctx, librarydb.CountWorkFieldManualParams{WorkID: workID, Field: "description"})
	if err != nil {
		return fmt.Errorf("library: read manual description: %w", err)
	}
	if manualDescription > 0 {
		write.Description = ""
	}
	if err := queries.UpdateWorkSeriesDetails(ctx, librarydb.UpdateWorkSeriesDetailsParams{
		CorrectedYear:    nullInt64(corrected),
		OriginalLanguage: languageCode(write.OriginalLanguage), Year: nullInt64(write.Year), RuntimeMs: nullInt64(write.RuntimeMs),
		Description: nullString(write.Description), UpdatedAt: at.Unix(), ID: workID,
	}); err != nil {
		return fmt.Errorf("library: update series details: %w", err)
	}

	source := write.AliasSource
	if err := queries.DeleteWorkTitlesBySource(ctx, librarydb.DeleteWorkTitlesBySourceParams{WorkID: workID, Source: nullString(source)}); err != nil {
		return fmt.Errorf("library: clear aliases: %w", err)
	}
	for _, alias := range write.Aliases {
		if strings.TrimSpace(alias) == "" {
			continue
		}
		if _, err := queries.AddWorkTitle(ctx, librarydb.AddWorkTitleParams{
			WorkID: workID, Title: alias, Normalized: strings.ToLower(strings.Join(strings.Fields(alias), " ")), Kind: "alias", Source: nullString(source),
		}); err != nil {
			return fmt.Errorf("library: add alias: %w", err)
		}
	}

	rows := make([]librarydb.SetWorkFieldParams, len(write.Fields))
	for index, field := range write.Fields {
		rows[index] = librarydb.SetWorkFieldParams{WorkID: workID, Field: field.Field, Provider: field.Provider, Value: nullString(field.Value), FetchedAt: at.Unix()}
	}
	if err := forgetDelivered(ctx, queries, workID, rows); err != nil {
		return err
	}
	if err := writeWorkFields(ctx, queries, workID, rows...); err != nil {
		return err
	}
	for _, date := range write.Dates {
		if err := queries.SetWorkDate(ctx, librarydb.SetWorkDateParams{WorkID: workID, Kind: date.Kind, Date: date.Date, Source: date.Source}); err != nil {
			return fmt.Errorf("library: set date: %w", err)
		}
	}
	if len(write.Genres) > 0 && write.GenreTree != "" {
		if err := assignGenres(ctx, queries, workID, write.GenreTree, write.GenreSource, write.Genres, write.KnownGenresOnly); err != nil {
			return fmt.Errorf("library: genres: %w", err)
		}
	}
	if write.Rating != nil {
		if err := queries.SetWorkRating(ctx, librarydb.SetWorkRatingParams{
			WorkID: workID, Provider: write.Rating.Provider, Score: write.Rating.Score, Votes: sql.NullInt64{Int64: write.Rating.Votes, Valid: write.Rating.Votes > 0}, FetchedAt: at.Unix(),
		}); err != nil {
			return fmt.Errorf("library: set rating: %w", err)
		}
	}
	for _, rating := range write.MoreRatings {
		if err := queries.SetWorkRating(ctx, librarydb.SetWorkRatingParams{
			WorkID: workID, Provider: rating.Provider, Score: rating.Score, Votes: sql.NullInt64{Int64: rating.Votes, Valid: rating.Votes > 0}, FetchedAt: at.Unix(),
		}); err != nil {
			return fmt.Errorf("library: set rating: %w", err)
		}
	}
	if write.Certification != "" {
		system := orDefault(write.CertificationSystem, "tv")
		before, err := queries.GetCertificationAge(ctx, librarydb.GetCertificationAgeParams{WorkID: workID, System: system})
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("library: read certification: %w", err)
		}
		if before.Int64 != write.CertificationAge || !before.Valid {
			if err := queries.MarkWorkItemsDirty(ctx, workID); err != nil {
				return fmt.Errorf("library: plan again after a new rating: %w", err)
			}
		}
		if err := queries.SetWorkCertification(ctx, librarydb.SetWorkCertificationParams{
			WorkID: workID, System: system, Rating: write.Certification,
			Age: sql.NullInt64{Int64: write.CertificationAge, Valid: true},
		}); err != nil {
			return fmt.Errorf("library: set certification: %w", err)
		}
	}
	if err := writeSeriesKeywords(ctx, queries, workID, write); err != nil {
		return err
	}
	if write.Franchise != nil {
		var collectionID int64
		err := joinFranchiseTx(ctx, queries, &collectionID, at.Unix(), write.Work.MediaType, write.Franchise.Provider, write.Franchise.ExternalID, write.Franchise.Name, workID)
		if err == nil && write.Franchise.PosterURL != "" {
			err = queries.SetCollectionPoster(ctx, librarydb.SetCollectionPosterParams{PosterUrl: write.Franchise.PosterURL, ID: collectionID})
		}
		if err == nil && (write.Franchise.Description != "" || write.Franchise.Author != "") {
			err = queries.SetCollectionDetail(ctx, librarydb.SetCollectionDetailParams{CollectionID: collectionID, Description: write.Franchise.Description, Author: write.Franchise.Author})
		}
		for _, extra := range write.Franchise.ExtraIDs {
			if err == nil {
				err = queries.LinkCollectionExternalID(ctx, librarydb.LinkCollectionExternalIDParams{Provider: extra.Provider, ExternalID: extra.ExternalID, CollectionID: collectionID})
			}
		}
		if err != nil {
			return fmt.Errorf("library: franchise: %w", err)
		}
	}
	return writeSeriesNetwork(ctx, queries, workID, write)
}

func writeMetadataMark(ctx context.Context, queries *librarydb.Queries, workID int64, mark MetadataMark) error {
	var err error
	switch mark {
	case MarkKept:
		return nil
	case MarkProvisional:
		err = queries.SetWorkClassification(ctx, librarydb.SetWorkClassificationParams{WorkID: workID, Kind: MetadataStateKind, Value: metadataProvisional})
	case MarkSettled:
		err = queries.DeleteWorkClassification(ctx, librarydb.DeleteWorkClassificationParams{WorkID: workID, Kind: MetadataStateKind, Value: metadataProvisional})
	}
	if err != nil {
		return fmt.Errorf("library: write metadata state of work %d: %w", workID, err)
	}
	return nil
}

func writeSeriesKeywords(ctx context.Context, queries *librarydb.Queries, workID int64, write SeriesWrite) error {
	for _, keyword := range write.Keywords {
		if err := queries.SetWorkClassification(ctx, librarydb.SetWorkClassificationParams{WorkID: workID, Kind: "keyword", Value: keyword, Source: write.GenreSource}); err != nil {
			return fmt.Errorf("library: set keyword: %w", err)
		}
	}
	return nil
}

func writeSeriesNetwork(ctx context.Context, queries *librarydb.Queries, workID int64, write SeriesWrite) error {
	if write.Network == "" {
		return nil
	}
	before, err := queries.ListOrganisationsOfWork(ctx, workID)
	if err != nil {
		return fmt.Errorf("library: networks before: %w", err)
	}
	if err := writeSeriesPrimaryNetwork(ctx, queries, workID, write); err != nil {
		return err
	}
	for _, network := range write.MoreNetworks {
		if err := linkSeriesNetwork(ctx, queries, workID, network, write.organisationKind()); err != nil {
			return err
		}
	}
	after, err := queries.ListOrganisationsOfWork(ctx, workID)
	if err != nil {
		return fmt.Errorf("library: networks after: %w", err)
	}
	return refreshOrganisations(ctx, queries, append(before, after...))
}

// linkSeriesNetwork finds the network by its provider id, else by name, creates it when new, and links it to the work.
func linkSeriesNetwork(ctx context.Context, queries *librarydb.Queries, workID int64, network SeriesNetworkWrite, kind string) error {
	id, _, err := resolveOrganisation(ctx, queries, OrganisationLink{
		Kind: kind, Name: network.Name, Provider: network.Provider, ExternalID: network.ExternalID, Country: network.Country,
		Aliases: network.Aliases,
	})
	if err != nil {
		return fmt.Errorf("library: network %q: %w", network.Name, err)
	}
	if network.LogoURL != "" {
		if err := queries.SetOrganisationLogo(ctx, librarydb.SetOrganisationLogoParams{Logo: network.LogoURL, ID: id}); err != nil {
			return fmt.Errorf("library: network logo %q: %w", network.Name, err)
		}
	}
	return queries.AddWorkOrganisation(ctx, librarydb.AddWorkOrganisationParams{WorkID: workID, OrganisationID: id, Role: kind})
}

func writeSeriesPrimaryNetwork(ctx context.Context, queries *librarydb.Queries, workID int64, write SeriesWrite) error {
	kind := write.organisationKind()
	organisation, err := queries.FindOrganisationByName(ctx, librarydb.FindOrganisationByNameParams{Kind: kind, Name: write.Network})
	if errors.Is(err, sql.ErrNoRows) {
		organisation, err = queries.CreateOrganisation(ctx, librarydb.CreateOrganisationParams{
			Name: write.Network, SortName: strings.ToLower(write.Network), Kind: kind, Country: nullString(write.NetworkCountry),
		})
	}
	if err != nil {
		return fmt.Errorf("library: network %q: %w", write.Network, err)
	}
	if err := queries.ClearWorkOrganisationRole(ctx, librarydb.ClearWorkOrganisationRoleParams{WorkID: workID, Role: kind}); err != nil {
		return fmt.Errorf("library: clear network: %w", err)
	}
	return queries.LinkWorkOrganisation(ctx, librarydb.LinkWorkOrganisationParams{WorkID: workID, OrganisationID: organisation.ID, Role: kind})
}

func upsertSeriesPart(ctx context.Context, queries *librarydb.Queries, workID int64, part SeriesPartWrite) (int64, error) {
	row, err := queries.UpsertWorkPart(ctx, librarydb.UpsertWorkPartParams{
		WorkID: workID, MediaRef: part.MediaRef, SortKey: part.SortKey, Title: nullString(part.Title), RuntimeMs: nullInt64(part.RuntimeMs),
		Date: nullString(part.Date), Monitored: boolToInt(part.MonitoredIfNew), AvailableAt: nullInt64(part.AvailableAt),
		AvailableConfidence: orDefault(part.AvailableConfidence, "unknown"), AvailableBasis: part.AvailableBasis,
		AvailableGrace: graceSeconds(part.AvailableGrace),
	})
	if err != nil {
		return 0, fmt.Errorf("library: upsert part %s: %w", part.MediaRef, err)
	}
	markLocal := queries.ClearWorkPartLocal
	if part.Local {
		markLocal = queries.MarkWorkPartLocal
	}
	if err := markLocal(ctx, row.ID); err != nil {
		return 0, fmt.Errorf("library: local mark %s: %w", part.MediaRef, err)
	}
	if part.Rating > 0 {
		if err := queries.SetWorkPartRating(ctx, librarydb.SetWorkPartRatingParams{
			Rating: sql.NullFloat64{Float64: part.Rating, Valid: true}, Votes: sql.NullInt64{Int64: part.Votes, Valid: part.Votes > 0}, WorkID: workID, MediaRef: part.MediaRef,
		}); err != nil {
			return 0, fmt.Errorf("library: rating %s: %w", part.MediaRef, err)
		}
	}
	for _, provider := range part.ReplaceAltProviders {
		if err := queries.DeleteAltNumberingByProvider(ctx, librarydb.DeleteAltNumberingByProviderParams{PartID: row.ID, Provider: provider}); err != nil {
			return 0, fmt.Errorf("library: clear alt numbers %s: %w", part.MediaRef, err)
		}
	}
	for _, alt := range part.AltNumbers {
		if err := queries.AddAltNumbering(ctx, librarydb.AddAltNumberingParams{PartID: row.ID, Scheme: alt.Scheme, Provider: alt.Provider, AltRef: alt.Ref}); err != nil {
			return 0, fmt.Errorf("library: alt number %s: %w", part.MediaRef, err)
		}
	}
	if len(part.AltTitles) > 0 {
		if err := queries.DeleteWorkPartTitlesByProvider(ctx, librarydb.DeleteWorkPartTitlesByProviderParams{PartID: row.ID, Provider: nullString(altTitleProvider)}); err != nil {
			return 0, fmt.Errorf("library: clear alt titles %s: %w", part.MediaRef, err)
		}
	}
	for _, alt := range part.AltTitles {
		if _, err := queries.AddWorkPartTitle(ctx, librarydb.AddWorkPartTitleParams{
			PartID: row.ID, Title: alt.Title, Normalized: strings.ToLower(strings.Join(strings.Fields(alt.Title), " ")),
			Language: nullString(alt.Language), Provider: nullString(altTitleProvider),
		}); err != nil {
			return 0, fmt.Errorf("library: alt title %s: %w", part.MediaRef, err)
		}
	}
	for _, id := range part.ExternalIDs {
		confidence := id.Confidence
		if confidence == 0 {
			confidence = 1
		}
		if err := queries.LinkWorkPartExternalID(ctx, librarydb.LinkWorkPartExternalIDParams{Provider: id.Provider, ExternalID: id.ExternalID, PartID: row.ID, Confidence: confidence}); err != nil {
			return 0, fmt.Errorf("library: part id %s: %w", part.MediaRef, err)
		}
	}
	return row.ID, nil
}

func orDefault(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}

// WorkByProviderID answers the work of the media type a provider id names, if the library has one.
func (s Series) WorkByProviderID(ctx context.Context, mediaType, provider, externalID string) (int64, bool, error) {
	work, err := librarydb.New(s.store.Read()).GetWorkOfTypeByExternalID(ctx, librarydb.GetWorkOfTypeByExternalIDParams{
		Provider: provider, ExternalID: externalID, MediaType: mediaType,
	})
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("library: look up work %s:%s: %w", provider, externalID, err)
	}
	return work.ID, true, nil
}

// WorksByProviderIDs answers the works of a media type that external ids of one provider name, by external id: one read per
// chunk of ids, for a page of candidates instead of one read each.
func (s Series) WorksByProviderIDs(ctx context.Context, mediaType, provider string, externalIDs []string) (map[string]int64, error) {
	found := map[string]int64{}
	queries := librarydb.New(s.store.Read())
	for chunk := range slices.Chunk(externalIDs, pendingChunk) {
		raw, err := json.Marshal(chunk)
		if err != nil {
			return nil, fmt.Errorf("library: provider ids: %w", err)
		}
		rows, err := queries.ListWorkIDsOfTypeByExternalIDs(ctx, librarydb.ListWorkIDsOfTypeByExternalIDsParams{Provider: provider, MediaType: mediaType, ExternalIds: string(raw)})
		if err != nil {
			return nil, fmt.Errorf("library: look up %d works of %s: %w", len(chunk), provider, err)
		}
		for _, row := range rows {
			found[row.ExternalID] = row.WorkID
		}
	}
	return found, nil
}

func graceSeconds(grace *time.Duration) sql.NullInt64 {
	if grace == nil {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: int64(*grace / time.Second), Valid: true}
}

// StampGrace gives every part with a time or a date the wait grace says for its confidence, a batch at a time, and
// answers how many parts changed.
func (s Series) StampGrace(ctx context.Context, grace AvailabilityGrace) (int, error) {
	high, medium, low := int64(grace.High/time.Second), int64(grace.Medium/time.Second), int64(grace.Low/time.Second)
	total := 0
	for {
		stale, err := librarydb.New(s.store.Read()).ListPartsWithStaleGrace(ctx, librarydb.ListPartsWithStaleGraceParams{
			High: high, Medium: medium, Low: low, Limit: dirtyBatchSize,
		})
		if err != nil {
			return total, fmt.Errorf("library: parts with a stale wait: %w", err)
		}
		if len(stale) == 0 {
			return total, nil
		}
		ids, err := json.Marshal(stale)
		if err != nil {
			return total, fmt.Errorf("library: encode part ids: %w", err)
		}
		err = s.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
			_, err := librarydb.New(tx).StampPartGrace(ctx, librarydb.StampPartGraceParams{
				High: high, Medium: medium, Low: low, Ids: string(ids),
			})
			return err
		})
		if err != nil {
			return total, fmt.Errorf("library: stamp part grace: %w", err)
		}
		total += len(stale)
	}
}

// PartID is one part of a work with one provider's id of it.
type PartID struct {
	PartID     int64
	MediaRef   string
	Title      string
	Date       string
	ExternalID string
	HasFile    bool
}

// PartIDs answers every part of the work with the provider's id of each, "" where it has none.
func (s Series) PartIDs(ctx context.Context, workID int64, provider string) ([]PartID, error) {
	rows, err := librarydb.New(s.store.Read()).ListPartIDs(ctx, librarydb.ListPartIDsParams{Provider: provider, WorkID: workID})
	if err != nil {
		return nil, fmt.Errorf("library: part ids of work %d: %w", workID, err)
	}
	parts := make([]PartID, len(rows))
	for i, row := range rows {
		parts[i] = PartID{PartID: row.ID, MediaRef: row.MediaRef, Title: row.Title, Date: row.Date, ExternalID: row.ExternalID, HasFile: row.HasFile}
	}
	return parts, nil
}

// PartMove is one part taking a new place in its work's numbering.
type PartMove struct {
	PartID         int64
	OldRef, NewRef string
	NewSortKey     string
}

// UnplacedRef prefixes the place of a part a renumbering sets aside: out of every group, its files kept.
const UnplacedRef = "unplaced:"

// Renumber gives parts new places in one transaction, keeping each part's id, files, credits and history.
func (s Series) Renumber(ctx context.Context, workID int64, moves []PartMove) error {
	err := s.store.Write(ctx, store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		// Through a temporary name first, so two parts trading places never meet on one.
		for _, move := range moves {
			temporary := "renumber:" + move.NewRef
			if err := queries.SetPartRef(ctx, librarydb.SetPartRefParams{NewRef: temporary, SortKey: move.NewSortKey, PartID: move.PartID}); err != nil {
				return fmt.Errorf("part %d: %w", move.PartID, err)
			}
			if err := queries.SetItemFileRefs(ctx, librarydb.SetItemFileRefsParams{NewRef: temporary, OldRef: move.OldRef, WorkID: workID}); err != nil {
				return fmt.Errorf("files of part %d: %w", move.PartID, err)
			}
		}
		for _, move := range moves {
			if err := queries.SetPartRef(ctx, librarydb.SetPartRefParams{NewRef: move.NewRef, SortKey: move.NewSortKey, PartID: move.PartID}); err != nil {
				return fmt.Errorf("part %d: %w", move.PartID, err)
			}
			if err := queries.SetItemFileRefs(ctx, librarydb.SetItemFileRefsParams{NewRef: move.NewRef, OldRef: "renumber:" + move.NewRef, WorkID: workID}); err != nil {
				return fmt.Errorf("files of part %d: %w", move.PartID, err)
			}
		}
		return recomputeWorkItemsTx(ctx, queries, workID, s.store.Now())
	})
	if err != nil {
		return fmt.Errorf("library: renumber work %d: %w", workID, err)
	}
	return nil
}

// Pruned is what one prune did: the parts it removed, and the ones the provider no longer lists that something holds on
// to (a file, an event), which stay.
type Pruned struct {
	Removed, Stranded []string
}

// ErrPruneTooLarge is a prune that would remove more than the share of a series' parts it may.
var ErrPruneTooLarge = errors.New("library: prune would remove too many parts")

// PruneParts removes the parts of a series that a provider no longer lists (not in keep), but only those nothing holds
// on to (no file, event or shared broadcast); more than maxShare of the parts is refused, as a badly answering provider
// would empty a series. It answers the refs removed and the ones held on to, and recounts.
func (s Series) PruneParts(ctx context.Context, workID int64, keep map[string]bool, maxShare float64) (Pruned, error) {
	var result Pruned
	var tooLarge error
	err := s.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		all, err := queries.ListWorkPartRefs(ctx, workID)
		if err != nil {
			return err
		}
		candidates, err := queries.ListPrunableWorkParts(ctx, workID)
		if err != nil {
			return err
		}
		var drop []librarydb.ListPrunableWorkPartsRow
		prunable := make(map[string]bool, len(candidates))
		for _, part := range candidates {
			prunable[part.MediaRef] = true
			if !keep[part.MediaRef] {
				drop = append(drop, part)
			}
		}
		for _, part := range all {
			if !keep[part.MediaRef] && !prunable[part.MediaRef] {
				result.Stranded = append(result.Stranded, part.MediaRef)
			}
		}
		large := float64(len(drop)) > maxShare*float64(len(all))
		lost := make([]string, 0, lostListed)
		for _, part := range drop[:min(len(drop), lostListed)] {
			lost = append(lost, part.MediaRef)
		}
		work, err := queries.GetWork(ctx, workID)
		if err != nil {
			return err
		}
		held, err := observeChange(ctx, queries, s.store.Now().Unix(), findings.PartsLost, workID, work.CanonicalTitle, large, []findings.Fact{
			{Key: "removed", Value: strings.Join(lost, ", ")}, {Key: "of", Value: fmt.Sprintf("%d / %d", len(drop), len(all))},
		})
		if err != nil {
			return err
		}
		// A work without files has nowhere to show the finding, and keeps its parts as before.
		if large && !held {
			if accepted, err := acceptedLoss(ctx, queries, workID); err != nil || !accepted {
				tooLarge = fmt.Errorf("%w: %d of %d", ErrPruneTooLarge, len(drop), len(all))
				return err
			}
		}
		if held {
			tooLarge = fmt.Errorf("%w: %d of %d", ErrPruneTooLarge, len(drop), len(all))
			return nil
		}
		for _, part := range drop {
			if err := queries.DeleteWorkPart(ctx, part.ID); err != nil {
				return err
			}
			result.Removed = append(result.Removed, part.MediaRef)
		}
		return recomputeWorkItemsTx(ctx, queries, workID, s.store.Now())
	})
	if err != nil {
		return Pruned{}, err
	}
	if tooLarge != nil {
		return Pruned{}, tooLarge
	}
	slices.Sort(result.Stranded)
	return result, nil
}

// SetDerivedField keeps a field Solarr worked out itself under provider "merge", dropping it when value is empty.
func (s Series) SetDerivedField(ctx context.Context, at time.Time, workID int64, field, value string) error {
	err := s.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		if value == "" {
			return queries.DeleteWorkFieldByProvider(ctx, librarydb.DeleteWorkFieldByProviderParams{WorkID: workID, Field: field, Provider: "merge"})
		}
		return writeWorkFields(ctx, queries, workID, librarydb.SetWorkFieldParams{
			WorkID: workID, Field: field, Provider: "merge", Value: sql.NullString{String: value, Valid: true}, FetchedAt: at.Unix(),
		})
	})
	if err != nil {
		return fmt.Errorf("library: set %s of work %d: %w", field, workID, err)
	}
	return nil
}

// WorkFieldOtherTitles is the work_field holding what else the work's author and series have, one title a line, per the
// source asked: a release naming one of them is not this work.
const WorkFieldOtherTitles = "other_titles"

// SetOtherTitles replaces what one source listed as the author's or series' other titles of a work.
func (s Series) SetOtherTitles(ctx context.Context, at time.Time, workID int64, provider string, titles []string) error {
	err := s.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		return writeWorkFields(ctx, librarydb.New(tx), workID, librarydb.SetWorkFieldParams{
			WorkID: workID, Field: WorkFieldOtherTitles, Provider: provider,
			Value: sql.NullString{String: strings.Join(titles, "\n"), Valid: true}, FetchedAt: at.Unix(),
		})
	})
	if err != nil {
		return fmt.Errorf("library: other titles of work %d: %w", workID, err)
	}
	return nil
}
