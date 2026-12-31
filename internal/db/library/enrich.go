package library

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
	"github.com/makearr/Solarr/internal/platform/language"
)

// PlaceholderEdition is one edition an Identifier chain resolved by external id but
// had no real metadata for yet -- kind 'unknown' is the marker any chain may leave
// (EditionLink's doc comment), not specific to music.
type PlaceholderEdition struct {
	EditionID int64
	WorkID    int64
	// ExternalID is the id the resolving link recorded as the edition's label
	// (EditionLink, resolveEdition) -- whatever a provider needs to look the real
	// data up.
	ExternalID string
}

// CountPlaceholderEditions is how many editions still wait on real metadata.
func (i Identity) CountPlaceholderEditions(ctx context.Context) (int64, error) {
	return librarydb.New(i.store.Read()).CountPlaceholderEditions(ctx)
}

// PlaceholderEditions returns up to limit editions still waiting on real metadata after
// afterEditionID, oldest first; the cursor walks past editions that failed, which stay placeholders.
func (i Identity) PlaceholderEditions(ctx context.Context, afterEditionID int64, limit int) ([]PlaceholderEdition, error) {
	rows, err := librarydb.New(i.store.Read()).ListPlaceholderEditions(ctx, librarydb.ListPlaceholderEditionsParams{
		AfterID: afterEditionID, PageSize: int64(limit),
	})
	if err != nil {
		return nil, fmt.Errorf("library: placeholder editions: %w", err)
	}
	out := make([]PlaceholderEdition, len(rows))
	for index, row := range rows {
		out[index] = PlaceholderEdition{EditionID: row.ID, WorkID: row.WorkID, ExternalID: row.Label}
	}
	return out, nil
}

// RootFoldersForWork lists the root folders work_root_folder recorded for a work
// (identity.go's resolveWork writes it as a side effect of ResolveWorks). The
// temporary bridge category filtering uses until desired_item exists for music.
func (i Identity) RootFoldersForWork(ctx context.Context, workID int64) ([]int64, error) {
	ids, err := librarydb.New(i.store.Read()).ListRootFoldersForWork(ctx, workID)
	if err != nil {
		return nil, fmt.Errorf("library: root folders for work: %w", err)
	}
	return ids, nil
}

// WorkExternalID looks up a work's external id under one provider, or ok=false if
// the work carries none from that provider.
func (i Identity) WorkExternalID(ctx context.Context, workID int64, provider string) (externalID string, ok bool, err error) {
	row, err := librarydb.New(i.store.Read()).GetWorkExternalIDByProvider(ctx,
		librarydb.GetWorkExternalIDByProviderParams{WorkID: workID, Provider: provider})
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("library: work external id: %w", err)
	}
	return row.ExternalID, true, nil
}

// WorkByExternalID answers the work behind an external id, found=false when there is none.
func (i Identity) WorkByExternalID(ctx context.Context, provider, externalID string) (workID int64, found bool, err error) {
	work, err := librarydb.New(i.store.Read()).GetWorkByExternalID(ctx, librarydb.GetWorkByExternalIDParams{
		Provider: provider, ExternalID: externalID,
	})
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("library: work by external id: %w", err)
	}
	return work.ID, true, nil
}

// WorksByExternalIDs answers the works that ids of one provider name, by id: one read per chunk, for a page of candidates.
func (i Identity) WorksByExternalIDs(ctx context.Context, provider string, externalIDs []string) (map[string]int64, error) {
	found := map[string]int64{}
	queries := librarydb.New(i.store.Read())
	for chunk := range slices.Chunk(externalIDs, pendingChunk) {
		raw, err := json.Marshal(chunk)
		if err != nil {
			return nil, fmt.Errorf("library: external ids: %w", err)
		}
		rows, err := queries.ListWorkIDsByExternalIDs(ctx, librarydb.ListWorkIDsByExternalIDsParams{Provider: provider, ExternalIds: string(raw)})
		if err != nil {
			return nil, fmt.Errorf("library: works of %d %s ids: %w", len(chunk), provider, err)
		}
		for _, row := range rows {
			found[row.ExternalID] = row.WorkID
		}
	}
	return found, nil
}

// FollowMergedIDs moves a work's and an edition's ids to what the provider now answers with (a
// merged MusicBrainz id), unless another holds the new id. Answers what moved.
func (i Identity) FollowMergedIDs(ctx context.Context, merged MergedIDs) (workMoved, editionMoved bool, err error) {
	err = i.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		if merged.WorkProvider != "" && merged.OldWorkID != "" && merged.NewWorkID != "" && merged.OldWorkID != merged.NewWorkID {
			rows, err := queries.RepointWorkExternalID(ctx, librarydb.RepointWorkExternalIDParams{
				NewID: merged.NewWorkID, Provider: merged.WorkProvider, OldID: merged.OldWorkID, WorkID: merged.WorkID,
			})
			if err != nil {
				return err
			}
			workMoved = rows > 0
		}
		if merged.EditionProvider != "" && merged.OldEditionID != "" && merged.NewEditionID != "" &&
			merged.OldEditionID != merged.NewEditionID {
			rows, err := queries.RepointEditionExternalID(ctx, librarydb.RepointEditionExternalIDParams{
				NewID: merged.NewEditionID, Provider: merged.EditionProvider, OldID: merged.OldEditionID,
				EditionID: merged.EditionID,
			})
			if err != nil {
				return err
			}
			editionMoved = rows > 0
			if editionMoved {
				if err := queries.KeepEditionAlias(ctx, librarydb.KeepEditionAliasParams{
					Provider: merged.EditionProvider, ExternalID: merged.OldEditionID,
					EditionID: merged.EditionID, Confidence: aliasConfidence,
				}); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		return false, false, fmt.Errorf("library: follow merged ids: %w", err)
	}
	return workMoved, editionMoved, nil
}

// aliasConfidence ranks an id that still resolves to an edition below the id the provider now uses.
const aliasConfidence = 0.5

// MergedIDs is one enrichment's asked-for and answered ids; an empty pair is left alone.
type MergedIDs struct {
	WorkID                                      int64
	WorkProvider, OldWorkID, NewWorkID          string
	EditionID                                   int64
	EditionProvider, OldEditionID, NewEditionID string
}

// KnownWorkNaming is an already known work and what it is named by: its canonical title, year and artist.
type KnownWorkNaming struct {
	WorkID     int64
	Title      string
	Year       *int64
	ArtistName string
	// ArtistDisambiguation tells same-named artists apart: the provider's comment, else the country.
	ArtistDisambiguation string
	// Disambiguation tells the work from another of its title.
	Disambiguation string
}

// KnownWork answers how the work an external id already resolves to is named, or ok=false.
func (i Identity) KnownWork(ctx context.Context, provider, externalID string) (KnownWorkNaming, bool, error) {
	row, err := librarydb.New(i.store.Read()).GetWorkNamingByExternalID(ctx,
		librarydb.GetWorkNamingByExternalIDParams{Provider: provider, ExternalID: externalID})
	if errors.Is(err, sql.ErrNoRows) {
		return KnownWorkNaming{}, false, nil
	}
	if err != nil {
		return KnownWorkNaming{}, false, fmt.Errorf("library: known work: %w", err)
	}
	known := KnownWorkNaming{WorkID: row.ID, Title: row.CanonicalTitle, ArtistName: row.LeadPersonName.String,
		ArtistDisambiguation: row.LeadPersonDisambiguation, Disambiguation: row.Disambiguation}
	if row.Year.Valid {
		known.Year = &row.Year.Int64
	}
	return known, true, nil
}

// EditionRefinement is what a placeholder edition becomes once a provider has
// answered -- naming only, exactly like EditionIdentity; RefineEdition's job is
// persisting it.
type EditionRefinement struct {
	Kind            string
	Year            *int64
	Format          string
	CatalogueNumber string
	Barcode         string
	RuntimeMs       *int64
	// Disambiguation, Packaging, Language and Script tell editions of one title apart; empty when the provider did not say.
	Disambiguation string
	Packaging      string
	Language       string
	Script         string
}

// PartIdentity is one part (track, episode, chapter, ...) to resolve-or-create
// under a work, mirroring WorkIdentity/EditionIdentity's naming-only shape.
type PartIdentity struct {
	MediaRef  string
	SortKey   string
	Title     string
	RuntimeMs *int64
	// Optional is a part the work may carry without owing it (a hidden pregap): matched when present, never missing.
	Optional bool
	// MediumTitle is the disc's own name and ArtistCredit the track's credited artists, empty when not told.
	MediumTitle  string
	ArtistCredit string
	// ExternalID links the resolved (or created) part to a provider id, e.g. a
	// MusicBrainz recording MBID. Optional: not every source names one.
	ExternalID *PartExternalID
	// AlsoKnownAs are further ids of the part, shared with other parts where the provider shares them.
	AlsoKnownAs []PartExternalID
}

// PartExternalID is one (provider, external id) pairing for a work_part.
type PartExternalID struct {
	Provider   string
	ExternalID string
	Confidence float64
}

// WorkDateStreet is the work_date.kind for a release group's first release date, the closest of ADR-23's vocabulary to MusicBrainz's format-independent FirstReleaseDate.
const WorkDateStreet = "street"

// RefineEdition replaces a placeholder edition's guesses and resolves its parts in one transaction, so a concurrent scan never sees half-written enrichment; workYear and workPrimaryType fill empty columns only, while workReleaseDate is upserted (no manual override exists yet).
func (i Identity) RefineEdition(
	ctx context.Context, at int64, editionID, workID int64, workYear *int64, workReleaseDate, workPrimaryType string,
	refinement EditionRefinement, parts []PartIdentity,
) error {
	err := i.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)

		twin, err := queries.FindEditionTwin(ctx, librarydb.FindEditionTwinParams{EditionID: editionID, Kind: refinement.Kind})
		switch {
		case err == nil:
			if err := foldEdition(ctx, queries, editionID, twin); err != nil {
				return fmt.Errorf("fold edition into %d: %w", twin, err)
			}
			if err := setEditionDetail(ctx, queries, twin, refinement); err != nil {
				return err
			}
		case errors.Is(err, sql.ErrNoRows):
			if err := queries.UpdateEdition(ctx, librarydb.UpdateEditionParams{
				ID: editionID, Kind: refinement.Kind, Year: nullInt64(refinement.Year),
				Format:          nullString(refinement.Format),
				CatalogueNumber: nullString(refinement.CatalogueNumber),
				Barcode:         nullString(refinement.Barcode),
				RuntimeMs:       nullInt64(refinement.RuntimeMs),
			}); err != nil {
				return fmt.Errorf("update edition: %w", err)
			}
			if err := setEditionDetail(ctx, queries, editionID, refinement); err != nil {
				return err
			}
		default:
			return fmt.Errorf("find edition twin: %w", err)
		}

		if err := refineWork(ctx, queries, at, workID, workYear, workReleaseDate, workPrimaryType); err != nil {
			return err
		}

		for _, part := range parts {
			if err := resolvePart(ctx, queries, workID, part); err != nil {
				return fmt.Errorf("part %s: %w", part.MediaRef, err)
			}
		}
		return nil
	})
	if err != nil && workGone(ctx, i.store, workID) {
		return nil
	}
	return err
}

// foldEdition makes a placeholder that turned out to be twin disappear into it: its ids become twin's
// aliases and everything that pointed at it points at twin.
func foldEdition(ctx context.Context, queries *librarydb.Queries, placeholder, twin int64) error {
	from, to := sql.NullInt64{Int64: placeholder, Valid: true}, sql.NullInt64{Int64: twin, Valid: true}
	if err := queries.MoveEditionExternalIDs(ctx, librarydb.MoveEditionExternalIDsParams{
		ToID: twin, Confidence: aliasConfidence, FromID: placeholder,
	}); err != nil {
		return err
	}
	if err := queries.MoveEditionDesiredItems(ctx, librarydb.MoveEditionDesiredItemsParams{ToID: to, FromID: from}); err != nil {
		return err
	}
	if err := queries.MoveEditionImportUnits(ctx, librarydb.MoveEditionImportUnitsParams{ToID: to, FromID: from}); err != nil {
		return err
	}
	if err := queries.MoveEditionPackItems(ctx, librarydb.MoveEditionPackItemsParams{ToID: to, FromID: from}); err != nil {
		return err
	}
	if err := queries.MoveEditionCredits(ctx, librarydb.MoveEditionCreditsParams{ToID: twin, FromID: placeholder}); err != nil {
		return err
	}
	if err := queries.DeleteEditionCredits(ctx, placeholder); err != nil {
		return err
	}
	return queries.DeleteEdition(ctx, placeholder)
}

// RefineWork is RefineEdition's work-level half alone, for a work identified
// at release-group level with no edition to refine: year and primary type fill
// only an empty column, the release date is upserted.
func (i Identity) RefineWork(
	ctx context.Context, at, workID int64, workYear *int64, workReleaseDate, workPrimaryType string,
) error {
	err := i.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		return refineWork(ctx, librarydb.New(tx), at, workID, workYear, workReleaseDate, workPrimaryType)
	})
	if err != nil && workGone(ctx, i.store, workID) {
		return nil
	}
	return err
}

func refineWork(
	ctx context.Context, queries *librarydb.Queries, at, workID int64,
	workYear *int64, workReleaseDate, workPrimaryType string,
) error {
	if workYear != nil {
		if err := queries.UpdateWorkYearIfNull(ctx, librarydb.UpdateWorkYearIfNullParams{
			ID: workID, Year: nullInt64(workYear), UpdatedAt: at,
		}); err != nil {
			return fmt.Errorf("update work year: %w", err)
		}
	}
	if workPrimaryType != "" {
		if err := queries.UpdateWorkSubtypeIfNull(ctx, librarydb.UpdateWorkSubtypeIfNullParams{
			ID: workID, Subtype: nullString(workPrimaryType), UpdatedAt: at,
		}); err != nil {
			return fmt.Errorf("update work primary type: %w", err)
		}
	}
	if workReleaseDate != "" {
		if err := queries.SetWorkDate(ctx, librarydb.SetWorkDateParams{
			WorkID: workID, Kind: WorkDateStreet, Region: "",
			Date: workReleaseDate, Source: "musicbrainz",
		}); err != nil {
			return fmt.Errorf("set work date: %w", err)
		}
	}
	return nil
}

// UnenrichedWork is a work identified by its release group that enrichment has not finished.
type UnenrichedWork struct {
	WorkID           int64
	ReleaseGroupMBID string
	HasEdition       bool
}

// UnenrichedWorks returns works after afterWorkID with a release-group id that placeholder-edition enrichment does not
// reach or left without a credit.
func (i Identity) UnenrichedWorks(ctx context.Context, afterWorkID, pageSize int64) ([]UnenrichedWork, error) {
	rows, err := librarydb.New(i.store.Read()).ListUnenrichedWorks(ctx,
		librarydb.ListUnenrichedWorksParams{AfterID: afterWorkID, PageSize: pageSize})
	if err != nil {
		return nil, fmt.Errorf("library: unenriched works: %w", err)
	}
	works := make([]UnenrichedWork, len(rows))
	for index, row := range rows {
		works[index] = UnenrichedWork{WorkID: row.WorkID, ReleaseGroupMBID: row.ReleaseGroupMbid, HasEdition: row.HasEdition != 0}
	}
	return works, nil
}

// EditionWork answers the work an edition belongs to.
func (i Identity) EditionWork(ctx context.Context, editionID int64) (int64, error) {
	edition, err := librarydb.New(i.store.Read()).GetEdition(ctx, editionID)
	if err != nil {
		return 0, fmt.Errorf("library: edition %d: %w", editionID, err)
	}
	return edition.WorkID, nil
}

// SecondaryClassification is the work_classification kind of MusicBrainz's secondary types.
const SecondaryClassification = "secondary"

// SetSecondaryTypes records the secondary types a provider answered for a work, replacing what that provider said
// before; nil means it did not answer them and changes nothing.
func (i Identity) SetSecondaryTypes(ctx context.Context, workID int64, source string, types []string) error {
	if types == nil {
		return nil
	}
	keep, err := json.Marshal(types)
	if err != nil {
		return fmt.Errorf("library: secondary types of work %d: %w", workID, err)
	}
	err = i.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		if err := queries.DropWorkClassifications(ctx, librarydb.DropWorkClassificationsParams{
			WorkID: workID, Kind: SecondaryClassification, Source: source, Keep: string(keep),
		}); err != nil {
			return err
		}
		for _, value := range types {
			if err := queries.SetWorkClassification(ctx, librarydb.SetWorkClassificationParams{
				WorkID: workID, Kind: SecondaryClassification, Value: value, Source: source,
			}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("library: secondary types of work %d: %w", workID, err)
	}
	return nil
}

// SetWorkDescription writes the description unconditionally, as nothing else writes it; separate from RefineEdition because it is work-level and sourced from Wikidata.
func (i Identity) SetWorkDescription(ctx context.Context, at, workID int64, description string) error {
	err := i.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		return librarydb.New(tx).SetWorkDescription(ctx, librarydb.SetWorkDescriptionParams{
			ID: workID, Description: nullString(description), UpdatedAt: at,
		})
	})
	if err != nil {
		return fmt.Errorf("library: set work %d description: %w", workID, err)
	}
	return nil
}

// SetWorkDisambiguation records what tells a work apart from another of its title; empty forgets it.
func (i Identity) SetWorkDisambiguation(ctx context.Context, workID int64, text string) error {
	err := i.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		if text == "" {
			return librarydb.New(tx).DeleteWorkDisambiguation(ctx, workID)
		}
		return librarydb.New(tx).SetWorkDisambiguation(ctx, librarydb.SetWorkDisambiguationParams{WorkID: workID, Text: text})
	})
	if err != nil {
		return fmt.Errorf("library: set work %d disambiguation: %w", workID, err)
	}
	return nil
}

// WithdrawEdition retires a placeholder edition whose release no longer exists; any other edition is left alone.
func (i Identity) WithdrawEdition(ctx context.Context, editionID int64) error {
	err := i.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		return librarydb.New(tx).WithdrawEdition(ctx, editionID)
	})
	if err != nil {
		return fmt.Errorf("library: withdraw edition %d: %w", editionID, err)
	}
	return nil
}

// RetitleWork names a work after its release group: a first scan names it after the album tag of
// whichever file it met first, one pressing's or one night's title among several.
func (i Identity) RetitleWork(ctx context.Context, at, workID int64, title, sortTitle string) error {
	err := i.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		return librarydb.New(tx).SetWorkTitle(ctx, librarydb.SetWorkTitleParams{
			CanonicalTitle: title, SortTitle: sortTitle, UpdatedAt: at, ID: workID,
		})
	})
	if err != nil {
		return fmt.Errorf("library: retitle work %d: %w", workID, err)
	}
	return nil
}

func setEditionDetail(ctx context.Context, queries *librarydb.Queries, editionID int64, refinement EditionRefinement) error {
	if refinement.Disambiguation == "" && refinement.Packaging == "" && refinement.Language == "" && refinement.Script == "" {
		return nil
	}
	if err := queries.SetEditionDetail(ctx, librarydb.SetEditionDetailParams{
		EditionID: editionID, Disambiguation: refinement.Disambiguation, Packaging: refinement.Packaging,
		Language: refinement.Language, Script: refinement.Script,
	}); err != nil {
		return fmt.Errorf("set edition detail: %w", err)
	}
	return nil
}

func resolvePart(ctx context.Context, queries *librarydb.Queries, workID int64, part PartIdentity) error {
	partID, err := findOrCreatePart(ctx, queries, workID, part)
	if err != nil {
		return err
	}
	if part.MediumTitle != "" || part.ArtistCredit != "" {
		if err := queries.SetWorkPartDetail(ctx, librarydb.SetWorkPartDetailParams{
			PartID: partID, MediumTitle: part.MediumTitle, ArtistCredit: part.ArtistCredit,
		}); err != nil {
			return fmt.Errorf("set part detail: %w", err)
		}
	}
	ids := part.AlsoKnownAs
	if part.ExternalID != nil {
		ids = append([]PartExternalID{*part.ExternalID}, ids...)
	}
	for _, id := range ids {
		if err := queries.LinkWorkPartExternalID(ctx, librarydb.LinkWorkPartExternalIDParams{
			Provider: id.Provider, ExternalID: id.ExternalID, PartID: partID, Confidence: id.Confidence,
		}); err != nil {
			return fmt.Errorf("link part id %s: %w", id.Provider, err)
		}
	}
	return nil
}

func findOrCreatePart(ctx context.Context, queries *librarydb.Queries, workID int64, part PartIdentity) (int64, error) {
	existing, err := queries.FindWorkPart(ctx, librarydb.FindWorkPartParams{WorkID: workID, MediaRef: part.MediaRef})
	if err == nil {
		return existing.ID, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("find part: %w", err)
	}

	created, err := queries.CreateWorkPart(ctx, librarydb.CreateWorkPartParams{
		WorkID: workID, MediaRef: part.MediaRef, SortKey: part.SortKey,
		Title: nullString(part.Title), RuntimeMs: nullInt64(part.RuntimeMs),
		Monitored: 1, Optional: boolToInt(part.Optional),
	})
	if err != nil {
		return 0, fmt.Errorf("create part: %w", err)
	}
	return created.ID, nil
}

// languageCode keeps one spelling of a language whichever provider named it ("eng", "English"), so filters find them all.
func languageCode(named string) sql.NullString {
	return nullString(cmp.Or(language.Code(named), named))
}

func nullString(s string) sql.NullString {
	return sql.NullString{String: s, Valid: s != ""}
}

func nullInt64(v *int64) sql.NullInt64 {
	if v == nil {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: *v, Valid: true}
}

// SetEditionAdvisory records an edition as explicit or clean; empty forgets it.
func (i Identity) SetEditionAdvisory(ctx context.Context, editionID int64, advisory string) error {
	return i.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		if advisory == "" {
			return librarydb.New(tx).ClearEditionAdvisory(ctx, editionID)
		}
		return librarydb.New(tx).SetEditionAdvisory(ctx, librarydb.SetEditionAdvisoryParams{EditionID: editionID, Advisory: advisory})
	})
}
