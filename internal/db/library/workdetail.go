package library

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
	"github.com/makearr/Solarr/internal/metadata/metaresolve"
)

// EditionDetail is one edition with the external ids recorded against it.
type EditionDetail struct {
	Edition     librarydb.Edition
	ExternalIDs []librarydb.EditionExternalID
	// Disambiguation, Packaging, Language and Script tell editions of one title apart; empty when no provider said.
	Disambiguation string
	Packaging      string
	Language       string
	Script         string
	// Advisory is "explicit", "clean" or empty where no provider said.
	Advisory string
}

// PartDetail is one work_part with the external ids recorded against it.
type PartDetail struct {
	Part        librarydb.WorkPart
	ExternalIDs []librarydb.WorkPartExternalID
	// File is what is actually on disk for this part, nil when nothing
	// covers it. Aligned per media_ref, the same link present_count is
	// counted from.
	File *PartFile
	// Wanted is the track's own SINGLE desired_item, nil until someone wants this track alone (todo 4.4), independent of Part.Monitored.
	Wanted *DesiredItemStatus
	// Credits are the part's own: an episode's guest stars, director and writers.
	Credits []PartCredit
	// AltNumbers are the part's numbers under other schemes, by scheme ("absolute").
	AltNumbers map[string]string
	// MediumTitle is the disc's own name and ArtistCredit the track's credited artists when they are not the album's.
	MediumTitle  string
	ArtistCredit string
	// Composition is what a music part's recording performs, when it is a movement of a larger work.
	Composition *RecordingWork
	// InEdition is the held collected edition that stands for the part, nil when none does.
	InEdition *EditionRef
}

// PartCredit is one person credited on a part.
type PartCredit struct {
	PersonID   int64
	PersonName string
	// ShownName is the name a name style lists them under, empty for their own.
	ShownName string
	Role      string
	Character string
}

// PartFile is the one file covering a part, and what probing measured of it.
type PartFile struct {
	MediaObjectID int64
	AudioCodec    string
	VideoCodec    string
	Container     string
	BitrateKbps   int64
	Lossless      bool
	// Extension is the file's own type, "m4a": ffprobe's container is a demuxer list.
	Extension string
	// RelPath is where the file is under its root folder, its primary path first.
	RelPath   string
	SizeBytes int64
	// What the probe measured of a video; empty for a field it did not read.
	Resolution, HDR, AudioChannels string
	// SampleRate in Hz and BitDepth in bits are 0 where the probe read none.
	SampleRate, BitDepth      int64
	VideoBitrateKbps          int64
	AudioLanguages, Subtitles []string
	// FrameRate is measured; CRF is the constant rate factor the encoder states, 0 when it states none.
	FrameRate, CRF float64
	// HeightPx and DurationMs are the picture's lines and the running time the probe read; 0 when it read none.
	HeightPx, DurationMs int64
	// PageCount, PageShort and PageLong are a comic file's pages and the median edges of its pages; ImageFormat their commonest format.
	PageCount, PageShort, PageLong int64
	ImageFormat                    string
	// ColourDepth is a video's bits per colour (0 unknown); ChapterCount its chapter marks (-1 never probed).
	ColourDepth, ChapterCount int64
	// ReleaseGroup is the group the file's name claims (empty when none).
	ReleaseGroup string
	// ReleaseTitle is the release the file came as, empty without a record; MismatchJSON what probing found it
	// claimed wrongly.
	ReleaseTitle, MismatchJSON string
	// Converted says Solarr transcoded the file, so a release name speaks of other bytes.
	Converted bool
}

// Credit is one work-level credit, with the person's own name -- the work
// detail page has no use for a bare person id.
type Credit struct {
	PersonID   int64
	PersonName string
	// ShownName is the name a name style lists them under, empty for their own.
	ShownName string
	Role      string
	Character string
	// ImageURL is the person's photo at its provider, empty without one.
	ImageURL string
	// Disambiguation tells same-named people apart: the provider's comment, else the country.
	Disambiguation string
	// ExternalIDs are the person's ids by provider; Detail alone fills them.
	ExternalIDs map[string]string
}

// Shown is the name the interface shows; naming and searching keep PersonName.
func (c Credit) Shown() string { return cmp.Or(c.ShownName, c.PersonName) }

// Shown is the name the interface shows.
func (c PartCredit) Shown() string { return cmp.Or(c.ShownName, c.PersonName) }

// DesiredItemStatus is one desired_item's own status -- the work's
// album-level SET (section 19.6) or one track's own SINGLE (todo 4.4) --
// what makes "9 of 12 tracks" a fact rather than OnDisk's coarse badge.
type DesiredItemStatus struct {
	ID            int64
	Monitored     bool
	RequiredCount *int64
	PresentCount  int64
	State         string
	// LastSearchedAt is the hunt queue's own record, 0 when this item has
	// never been searched for.
	LastSearchedAt int64
	// AvailableFrom is when the item's next part comes out while it owes nothing yet; 0 otherwise.
	AvailableFrom int64
}

// WorkDetail is a work's fields, editions, parts, credits, genres and external ids; RootFolderIDs is display data (OnDisk, section 21.3) and half of ADR-27 visibility, CategoryIDs the other half.
type WorkDetail struct {
	Work librarydb.Work
	// Disambiguation tells a work from another of its title, as its provider says; usually empty.
	Disambiguation string
	ExternalIDs    []librarydb.WorkExternalID
	Editions       []EditionDetail
	Parts          []PartDetail
	Credits        []Credit
	Genres         []string
	// Tags are the work's tags, genres and free labels, by name, each once.
	Tags []TagName
	// Rating is the work's certification ("PG-13"), "" when it has none; RatingAge its youngest age, -1 unrated.
	Rating    string
	RatingAge int64
	// Scores are the provider ratings on a 0..10 scale, by provider.
	Scores        []WorkScore
	RootFolderIDs []int64
	CategoryIDs   []int64
	// HasFiles is whether one of its files is still on disk.
	HasFiles bool
	// Wanted is nil when nothing has ever wanted this album -- no scan, no
	// subscription, no user request.
	Wanted *DesiredItemStatus
	// Files are the files of a work with no parts, one per version.
	Files []PartFile
	// Organisations are the studios, networks or labels the work belongs to.
	Organisations []WorkOrganisation
	// Groups are the work's SET items: an album's one, with no ref, or a series' seasons.
	Groups []GroupStatus
	// Provisional is whether its metadata came only from a media server of the person's own (D1).
	Provisional bool
}

// WorkScore is one provider's rating of a work, normalised to 0..10.
type WorkScore struct {
	Provider string
	Score    float64
	Votes    int64
}

// WorkOrganisation is one organisation a work belongs to, in its role there.
type WorkOrganisation struct {
	ID         int64
	Name, Role string
}

// GroupStatus is one SET item of a work: the parts "<Ref>:..." below it, or every part for an empty Ref.
type GroupStatus struct {
	Ref     string
	SortKey string
	DesiredItemStatus
}

// PartCursor is a position in a work's parts: the sort key, the id breaking ties.
type PartCursor struct {
	SortKey string
	ID      int64
}

// OnDisk reports whether one of the work's files is still on disk. Per-part presence is PartDetail.File, aligned
// through desired_item_file.media_ref.
func (d WorkDetail) OnDisk() bool { return d.HasFiles }

// WorkHeadline is a work's own row and its credits: what a list of downloads needs to name one.
type WorkHeadline struct {
	Work    librarydb.Work
	Credits []Credit
}

// Headline reads a work's row and credits in two queries, where Detail reads its editions, parts and files too.
func (w Works) Headline(ctx context.Context, id int64) (WorkHeadline, error) {
	queries := librarydb.New(w.store.Read())
	work, err := queries.GetWork(ctx, id)
	if err != nil {
		return WorkHeadline{}, fmt.Errorf("library: work headline: get work: %w", err)
	}
	rows, err := queries.ListCreditsForWorkWithPerson(ctx, id)
	if err != nil {
		return WorkHeadline{}, fmt.Errorf("library: work headline: credits: %w", err)
	}
	credits := make([]Credit, len(rows))
	for index, row := range rows {
		credits[index] = Credit{PersonID: row.PersonID, PersonName: row.PersonName, ShownName: row.ShownName, Role: row.Role, Character: row.Character, ImageURL: row.ImageUrl, Disambiguation: row.Disambiguation}
	}
	return WorkHeadline{Work: work, Credits: credits}, nil
}

// Detail composes one work's full structural detail. A missing id surfaces
// sql.ErrNoRows through GetWork, wrapped: callers use errors.Is to detect it.
func (w Works) Detail(ctx context.Context, id int64) (WorkDetail, error) {
	queries := librarydb.New(w.store.Read())

	work, err := queries.GetWork(ctx, id)
	if err != nil {
		return WorkDetail{}, fmt.Errorf("library: work detail: get work: %w", err)
	}

	externalIDs, err := queries.ListWorkExternalIDs(ctx, id)
	if err != nil {
		return WorkDetail{}, fmt.Errorf("library: work detail: work external ids: %w", err)
	}

	editions, err := queries.ListEditions(ctx, id)
	if err != nil {
		return WorkDetail{}, fmt.Errorf("library: work detail: editions: %w", err)
	}
	editionIDs := make([]int64, len(editions))
	for index, edition := range editions {
		editionIDs[index] = edition.ID
	}
	editionExternalIDsOf, err := externalIDsOfEditions(ctx, queries, editionIDs)
	if err != nil {
		return WorkDetail{}, fmt.Errorf("library: work detail: edition external ids: %w", err)
	}
	detailRows, err := queries.ListEditionDetailsOfWork(ctx, id)
	if err != nil {
		return WorkDetail{}, fmt.Errorf("library: work detail: edition details: %w", err)
	}
	detailOf := make(map[int64]librarydb.EditionDetail, len(detailRows))
	for _, row := range detailRows {
		detailOf[row.EditionID] = row
	}
	advisoryRows, err := queries.ListEditionAdvisoriesOfWork(ctx, id)
	if err != nil {
		return WorkDetail{}, fmt.Errorf("library: work detail: edition advisories: %w", err)
	}
	advisoryOf := make(map[int64]string, len(advisoryRows))
	for _, row := range advisoryRows {
		advisoryOf[row.EditionID] = row.Advisory
	}
	editionDetails := make([]EditionDetail, len(editions))
	for index, edition := range editions {
		detail := detailOf[edition.ID]
		editionDetails[index] = EditionDetail{
			Edition: edition, ExternalIDs: editionExternalIDsOf[edition.ID], Disambiguation: detail.Disambiguation, Advisory: advisoryOf[edition.ID],
			Packaging: detail.Packaging, Language: detail.Language, Script: detail.Script,
		}
	}

	parts, err := queries.ListWorkParts(ctx, id)
	if err != nil {
		return WorkDetail{}, fmt.Errorf("library: work detail: parts: %w", err)
	}
	partDetails, err := detailParts(ctx, queries, id, parts)
	if err != nil {
		return WorkDetail{}, err
	}

	classifications, err := queries.ListWorkClassifications(ctx, id)
	if err != nil {
		return WorkDetail{}, fmt.Errorf("library: work detail: classifications: %w", err)
	}
	provisional := slices.ContainsFunc(classifications, func(row librarydb.WorkClassification) bool {
		return row.Kind == MetadataStateKind && row.Value == metadataProvisional
	})

	rootFolderIDs, err := queries.ListRootFoldersForWork(ctx, id)
	if err != nil {
		return WorkDetail{}, fmt.Errorf("library: work detail: root folders: %w", err)
	}

	creditRows, err := queries.ListCreditsForWorkWithPerson(ctx, id)
	if err != nil {
		return WorkDetail{}, fmt.Errorf("library: work detail: credits: %w", err)
	}
	credits := make([]Credit, len(creditRows))
	for index, row := range creditRows {
		credits[index] = Credit{PersonID: row.PersonID, PersonName: row.PersonName, ShownName: row.ShownName, Role: row.Role, Character: row.Character, ImageURL: row.ImageUrl, Disambiguation: row.Disambiguation}
	}

	personIDs, err := queries.ListCreditedPersonIDs(ctx, id)
	if err != nil {
		return WorkDetail{}, fmt.Errorf("library: work detail: credited person ids: %w", err)
	}
	for _, row := range personIDs {
		for index := range credits {
			if credits[index].PersonID != row.PersonID {
				continue
			}
			if credits[index].ExternalIDs == nil {
				credits[index].ExternalIDs = map[string]string{}
			}
			credits[index].ExternalIDs[row.Provider] = row.ExternalID
		}
	}
	apart, err := queries.ListWorkDisambiguation(ctx, id)
	if err != nil {
		return WorkDetail{}, fmt.Errorf("library: work detail: disambiguation: %w", err)
	}

	tagRows, err := queries.ListTagsForSubjectWithName(ctx, librarydb.ListTagsForSubjectWithNameParams{
		SubjectType: "work", SubjectID: id,
	})
	if err != nil {
		return WorkDetail{}, fmt.Errorf("library: work detail: genres: %w", err)
	}
	genres := make([]string, 0, len(tagRows))
	var tags []TagName
	for _, row := range tagRows {
		if len(tags) > 0 && tags[len(tags)-1].ID == row.TagID {
			continue // the same tag from a second source
		}
		genres = append(genres, row.TagName)
		tags = append(tags, TagName{ID: row.TagID, Name: row.TagName})
	}

	items, err := queries.ListDesiredItemsForWork(ctx, id)
	if err != nil {
		return WorkDetail{}, fmt.Errorf("library: work detail: desired items: %w", err)
	}
	searchTimes, err := queries.ListHuntSearchTimesForWork(ctx, id)
	if err != nil {
		return WorkDetail{}, fmt.Errorf("library: work detail: hunt times: %w", err)
	}
	lastSearched := make(map[int64]int64, len(searchTimes))
	for _, row := range searchTimes {
		lastSearched[row.DesiredItemID] = row.LastSearchedAt
	}
	var wanted *DesiredItemStatus
	trackWanted := make(map[string]*DesiredItemStatus, len(items))
	categoryIDs := make([]int64, 0, len(items))
	seenCategory := make(map[int64]bool, len(items))
	for _, item := range items {
		if !seenCategory[item.CategoryID] {
			seenCategory[item.CategoryID] = true
			categoryIDs = append(categoryIDs, item.CategoryID)
		}
		status := DesiredItemStatus{
			ID: item.ID, Monitored: item.Monitored == 1, PresentCount: item.PresentCount,
			State: item.State, LastSearchedAt: lastSearched[item.ID],
		}
		if item.RequiredCount.Valid {
			status.RequiredCount = &item.RequiredCount.Int64
		}
		switch {
		case wanted == nil && item.SatisfactionKind == "SET" && !item.EditionID.Valid && item.MediaRef == "":
			wanted = &status
		case item.SatisfactionKind == "SINGLE" && item.MediaRef != "":
			trackWanted[item.MediaRef] = &status
		}
	}
	for index := range partDetails {
		partDetails[index].Wanted = trackWanted[partDetails[index].Part.MediaRef]
	}
	var groups []GroupStatus
	for _, item := range items {
		if item.SatisfactionKind != "SET" || item.EditionID.Valid {
			continue
		}
		group := GroupStatus{Ref: item.MediaRef, SortKey: item.MediaSortKey, DesiredItemStatus: DesiredItemStatus{
			ID: item.ID, Monitored: item.Monitored == 1, PresentCount: item.PresentCount, State: item.State,
			LastSearchedAt: lastSearched[item.ID], AvailableFrom: item.AvailableFrom.Int64,
		}}
		if item.RequiredCount.Valid {
			group.RequiredCount = &item.RequiredCount.Int64
		}
		groups = append(groups, group)
	}
	slices.SortStableFunc(groups, func(a, b GroupStatus) int { return strings.Compare(a.SortKey, b.SortKey) })
	hasFiles, err := queries.WorkHasLiveFile(ctx, id)
	if err != nil {
		return WorkDetail{}, fmt.Errorf("library: work detail: files: %w", err)
	}

	var wholeFiles []PartFile
	if len(partDetails) == 0 {
		rows, err := queries.ListWholeFilesForWork(ctx, id)
		if err != nil {
			return WorkDetail{}, fmt.Errorf("library: work detail: whole files: %w", err)
		}
		for _, row := range rows {
			wholeFiles = append(wholeFiles, PartFile{
				MediaObjectID: row.MediaObjectID, AudioCodec: row.AudioCodec.String, VideoCodec: row.VideoCodec.String,
				Container: row.Container.String, BitrateKbps: bitrateKbps(row.OverallBitrate, row.AudioBitrate, row.VideoCodec.String != ""),
				Lossless: row.Lossless.Valid && row.Lossless.Int64 == 1, Extension: strings.ToLower(strings.TrimPrefix(path.Ext(row.RelPath), ".")),
				RelPath: row.RelPath, SizeBytes: row.SizeBytes, Resolution: row.Resolution.String, HDR: row.Hdr.String,
				AudioChannels: row.AudioChannels.String, VideoBitrateKbps: row.VideoBitrate.Int64 / 1000,
				SampleRate: row.SampleRate.Int64, BitDepth: row.BitDepth.Int64,
				AudioLanguages: jsonStrings(row.Languages), Subtitles: jsonStrings(row.Subtitles),
				FrameRate: row.FrameRate.Float64, CRF: row.Crf.Float64, HeightPx: row.Height.Int64, DurationMs: row.DurationMs.Int64,
				PageCount: row.PageCount.Int64, PageShort: row.Width.Int64, PageLong: row.Height.Int64, ImageFormat: row.ImageFormat.String,
				ColourDepth: row.ColourDepth.Int64, ChapterCount: chapterCountOrUnknown(row.ChapterCount), ReleaseGroup: row.ReleaseGroup,
				ReleaseTitle: row.ReleaseTitle.String, MismatchJSON: row.AttributeMismatchJson.String, Converted: row.Converted == 1,
			})
		}
	}

	organisations, err := queries.ListNamedOrganisationsForWork(ctx, id)
	if err != nil {
		return WorkDetail{}, fmt.Errorf("library: work detail: organisations: %w", err)
	}
	var named []WorkOrganisation
	for _, row := range organisations {
		named = append(named, WorkOrganisation{ID: row.OrganisationID, Name: row.Name, Role: row.Role})
	}

	rating, err := queries.GetWorkCertification(ctx, id)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return WorkDetail{}, fmt.Errorf("library: work detail: certification: %w", err)
	}
	if errors.Is(err, sql.ErrNoRows) {
		rating.Age = -1
	}

	scoreRows, err := queries.ListWorkRatings(ctx, id)
	if err != nil {
		return WorkDetail{}, fmt.Errorf("library: work detail: ratings: %w", err)
	}
	var scores []WorkScore
	for _, row := range scoreRows {
		scores = append(scores, WorkScore{Provider: row.Provider, Score: row.Score, Votes: row.Votes})
	}

	return WorkDetail{
		Scores: scores, Rating: rating.Rating, RatingAge: rating.Age, Tags: tags,
		Files: wholeFiles, Organisations: named,
		Work: work, Disambiguation: strings.Join(apart, ""), ExternalIDs: externalIDs, Editions: editionDetails,
		Parts: partDetails, Credits: credits, Genres: genres, RootFolderIDs: rootFolderIDs,
		CategoryIDs: categoryIDs, Wanted: wanted, Groups: groups, HasFiles: hasFiles == 1, Provisional: provisional,
	}, nil
}

// Parts answers one page of a work's parts, of one group or of all with groupRef "", each with its file and its own
// wanted item.
func (w Works) Parts(ctx context.Context, workID int64, groupRef string, after PartCursor, limit int) ([]PartDetail, error) {
	queries := librarydb.New(w.store.Read())
	parts, err := queries.ListWorkPartsPage(ctx, librarydb.ListWorkPartsPageParams{
		WorkID: workID, GroupRef: groupRef, AfterSortKey: after.SortKey, AfterID: after.ID, PageSize: int64(limit),
	})
	if err != nil {
		return nil, fmt.Errorf("library: parts of work %d: %w", workID, err)
	}
	details, err := detailParts(ctx, queries, workID, parts)
	if err != nil {
		return nil, err
	}
	items, err := queries.ListDesiredItemsForWork(ctx, workID)
	if err != nil {
		return nil, fmt.Errorf("library: parts of work %d: %w", workID, err)
	}
	for _, item := range items {
		if item.SatisfactionKind != "SINGLE" || item.MediaRef == "" {
			continue
		}
		for index := range details {
			if details[index].Part.MediaRef == item.MediaRef {
				status := DesiredItemStatus{ID: item.ID, Monitored: item.Monitored == 1, PresentCount: item.PresentCount, State: item.State}
				if item.RequiredCount.Valid {
					status.RequiredCount = &item.RequiredCount.Int64
				}
				details[index].Wanted = &status
			}
		}
	}
	return details, nil
}

// detailParts gives parts their external ids and the file covering each.
func detailParts(ctx context.Context, queries *librarydb.Queries, id int64, parts []librarydb.WorkPart) ([]PartDetail, error) {
	partFiles, err := queries.ListPartFilesForWork(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("library: work detail: part files: %w", err)
	}
	fileByRef := make(map[string]PartFile, len(partFiles))
	for _, row := range partFiles {
		if _, seen := fileByRef[row.MediaRef]; seen {
			continue
		}
		fileByRef[row.MediaRef] = PartFile{
			MediaObjectID: row.MediaObjectID,
			AudioCodec:    row.AudioCodec.String,
			VideoCodec:    row.VideoCodec.String,
			Container:     row.Container.String,
			BitrateKbps:   bitrateKbps(row.OverallBitrate, row.AudioBitrate, row.VideoCodec.String != ""),
			Lossless:      row.Lossless.Valid && row.Lossless.Int64 == 1,
			Extension:     strings.ToLower(strings.TrimPrefix(path.Ext(row.RelPath), ".")),
			RelPath:       row.RelPath,
			SizeBytes:     row.SizeBytes, Resolution: row.Resolution.String, HDR: row.Hdr.String,
			AudioChannels: row.AudioChannels.String, VideoBitrateKbps: row.VideoBitrate.Int64 / 1000,
			SampleRate: row.SampleRate.Int64, BitDepth: row.BitDepth.Int64,
			AudioLanguages: jsonStrings(row.Languages), Subtitles: jsonStrings(row.Subtitles),
			FrameRate: row.FrameRate.Float64, CRF: row.Crf.Float64, HeightPx: row.Height.Int64, DurationMs: row.DurationMs.Int64,
			PageCount: row.PageCount.Int64, PageShort: row.Width.Int64, PageLong: row.Height.Int64, ImageFormat: row.ImageFormat.String,
			ColourDepth: row.ColourDepth.Int64, ChapterCount: chapterCountOrUnknown(row.ChapterCount), ReleaseGroup: row.ReleaseGroup,
			ReleaseTitle: row.ReleaseTitle.String, MismatchJSON: row.AttributeMismatchJson.String, Converted: row.Converted == 1,
		}
	}
	partIDs := make([]int64, len(parts))
	for index, part := range parts {
		partIDs[index] = part.ID
	}
	creditsOf := map[int64][]PartCredit{}
	altNumbersOf := map[int64]map[string]string{}
	if len(partIDs) > 0 {
		credits, err := queries.ListCreditsForParts(ctx, librarydb.ListCreditsForPartsParams{WorkID: id, PartIds: partIDs})
		if err != nil {
			return nil, fmt.Errorf("library: work detail: part credits: %w", err)
		}
		for _, credit := range credits {
			creditsOf[credit.PartID] = append(creditsOf[credit.PartID], PartCredit{
				PersonID: credit.PersonID, PersonName: credit.PersonName, ShownName: credit.ShownName, Role: credit.Role, Character: credit.Character,
			})
		}
		numbers, err := queries.ListAltNumbersForParts(ctx, partIDs)
		if err != nil {
			return nil, fmt.Errorf("library: work detail: part numbers: %w", err)
		}
		for _, number := range numbers {
			// The other orderings' places are for matching, not for reading off a part.
			if strings.HasPrefix(number.Scheme, AltSchemeOrderPrefix) {
				continue
			}
			if altNumbersOf[number.PartID] == nil {
				altNumbersOf[number.PartID] = map[string]string{}
			}
			if _, have := altNumbersOf[number.PartID][number.Scheme]; !have {
				altNumbersOf[number.PartID][number.Scheme] = number.AltRef
			}
		}
	}

	detailRows, err := queries.ListWorkPartDetails(ctx, partIDs)
	if err != nil {
		return nil, fmt.Errorf("library: work detail: part details: %w", err)
	}
	detailOf := make(map[int64]librarydb.WorkPartDetail, len(detailRows))
	for _, row := range detailRows {
		detailOf[row.PartID] = row
	}

	editions, err := queries.ListHeldCoverageOfWork(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("library: work detail: coverage: %w", err)
	}
	editionOf := make(map[string]*EditionRef, len(editions))
	for _, edition := range editions {
		if _, taken := editionOf[edition.CoveredRef]; !taken {
			editionOf[edition.CoveredRef] = &EditionRef{WorkID: edition.EditionWorkID, Title: edition.EditionTitle}
		}
	}
	partExternalIDsOf, err := externalIDsOfParts(ctx, queries, partIDs)
	if err != nil {
		return nil, fmt.Errorf("library: work detail: part external ids: %w", err)
	}
	partDetails := make([]PartDetail, len(parts))
	composed, err := recordingWorks(ctx, queries, id)
	if err != nil {
		return nil, err
	}
	for index, part := range parts {
		partDetails[index] = PartDetail{Part: part, ExternalIDs: partExternalIDsOf[part.ID], Credits: creditsOf[part.ID], AltNumbers: altNumbersOf[part.ID],
			MediumTitle: detailOf[part.ID].MediumTitle, ArtistCredit: detailOf[part.ID].ArtistCredit, InEdition: editionOf[part.MediaRef]}
		for _, external := range partExternalIDsOf[part.ID] {
			if work, found := composed[external.ExternalID]; found && work.Number > 0 {
				partDetails[index].Composition = &work
			}
		}
		if file, found := fileByRef[part.MediaRef]; found {
			partDetails[index].File = &file
		}
	}

	return partDetails, nil
}

// bitrateKbps prefers the whole file's measured rate and falls back to the
// audio stream's, both stored in bits per second.
func bitrateKbps(overall, audio sql.NullInt64, video bool) int64 {
	switch {
	// A video's overall rate is mostly picture; the audio stream's is the one the file is judged on.
	case video:
		return audio.Int64 / 1000
	case overall.Valid && overall.Int64 > 0:
		return overall.Int64 / 1000
	case audio.Valid && audio.Int64 > 0:
		return audio.Int64 / 1000
	default:
		return 0
	}
}

// Places answers the root folders a work is on and the libraries that want it; sql.ErrNoRows for no such work.
func (w Works) Places(ctx context.Context, id int64) (rootFolderIDs, categoryIDs []int64, err error) {
	queries := librarydb.New(w.store.Read())
	if _, err := queries.GetWork(ctx, id); err != nil {
		return nil, nil, fmt.Errorf("library: places of work %d: %w", id, err)
	}
	if rootFolderIDs, err = queries.ListRootFoldersForWork(ctx, id); err != nil {
		return nil, nil, fmt.Errorf("library: places of work %d: %w", id, err)
	}
	items, err := queries.ListDesiredItemsForWork(ctx, id)
	if err != nil {
		return nil, nil, fmt.Errorf("library: places of work %d: %w", id, err)
	}
	for _, item := range items {
		if !slices.Contains(categoryIDs, item.CategoryID) {
			categoryIDs = append(categoryIDs, item.CategoryID)
		}
	}
	return rootFolderIDs, categoryIDs, nil
}

// ErrNoWantedItem reports a work, group or part that no wanted item covers, so there is nothing to search.
var ErrNoWantedItem = errors.New("library: nothing wanted covers it")

// SearchScope names what of a work a search is for: one group by its ref, one part by its id, or neither for the
// work's own item.
type SearchScope struct {
	Group  *string
	PartID *int64
}

// WantedItemFor answers the SET item a scope is searched through and the ref of the part it narrows to, if any.
func (w Works) WantedItemFor(ctx context.Context, workID int64, scope SearchScope) (int64, string, error) {
	queries := librarydb.New(w.store.Read())
	items, err := queries.ListDesiredItemsForWork(ctx, workID)
	if err != nil {
		return 0, "", fmt.Errorf("library: wanted item of work %d: %w", workID, err)
	}
	items = slices.DeleteFunc(items, func(item librarydb.DesiredItem) bool { return item.SatisfactionKind != "SET" })
	ref := ""
	switch {
	case scope.PartID != nil:
		part, err := queries.GetWorkPart(ctx, *scope.PartID)
		if errors.Is(err, sql.ErrNoRows) || err == nil && part.WorkID != workID {
			return 0, "", ErrPartNotFound
		}
		if err != nil {
			return 0, "", fmt.Errorf("library: wanted item of work %d: %w", workID, err)
		}
		partRef := part.MediaRef
		// The group whose ref scopes the part, before the work's own item.
		slices.SortStableFunc(items, func(a, b librarydb.DesiredItem) int { return len(b.MediaRef) - len(a.MediaRef) })
		for _, item := range items {
			if partInScope(partRef, item.MediaRef) {
				return item.ID, partRef, nil
			}
		}
		return 0, "", ErrNoWantedItem
	case scope.Group != nil:
		ref = *scope.Group
	}
	for _, item := range items {
		if item.MediaRef == ref {
			return item.ID, "", nil
		}
	}
	return 0, "", ErrNoWantedItem
}

// MediaTypeOf answers a work's media type; sql.ErrNoRows for no such work.
func (w Works) MediaTypeOf(ctx context.Context, workID int64) (string, error) {
	work, err := librarydb.New(w.store.Read()).GetWork(ctx, workID)
	if err != nil {
		return "", fmt.Errorf("library: media type of work %d: %w", workID, err)
	}
	return work.MediaType, nil
}

// TitleOf answers a work's canonical title; sql.ErrNoRows for no such work.
func (w Works) TitleOf(ctx context.Context, workID int64) (string, error) {
	work, err := librarydb.New(w.store.Read()).GetWork(ctx, workID)
	if err != nil {
		return "", fmt.Errorf("library: title of work %d: %w", workID, err)
	}
	return work.CanonicalTitle, nil
}

// SetManualField gives a work field a value of the user's own, which every provider's value gives way to; an empty
// value returns the field to the providers'.
func (w Works) SetManualField(ctx context.Context, at time.Time, workID int64, field, value string) error {
	err := w.store.Write(ctx, store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		if value == "" {
			return queries.DeleteWorkFieldByProvider(ctx, librarydb.DeleteWorkFieldByProviderParams{WorkID: workID, Field: field, Provider: metaresolve.ManualProvider})
		}
		return writeWorkFields(ctx, queries, workID, librarydb.SetWorkFieldParams{
			WorkID: workID, Field: field, Provider: metaresolve.ManualProvider, Value: sql.NullString{String: value, Valid: true}, FetchedAt: at.Unix(),
		})
	})
	if err != nil {
		return fmt.Errorf("library: set %s of work %d: %w", field, workID, err)
	}
	return nil
}

// ManualFields answers the work's fields the user set themselves, by field.
func (w Works) ManualFields(ctx context.Context, workID int64) (map[string]string, error) {
	fields, err := librarydb.New(w.store.Read()).ListWorkFields(ctx, workID)
	if err != nil {
		return nil, fmt.Errorf("library: fields of work %d: %w", workID, err)
	}
	manual := map[string]string{}
	for _, field := range fields {
		if field.Provider == metaresolve.ManualProvider && field.Value.Valid {
			manual[field.Field] = field.Value.String
		}
	}
	return manual, nil
}

// FileRate is one video file of a library with what its bitrate is judged from.
type FileRate struct {
	MediaObjectID, WorkID int64
	Title, MediaRef       string
	SizeBytes, DurationMs int64
	OverallBitrate        int64
}

// FileRates answers every primary file of a library, audio and video alike, for judging how far each is from the library's target.
func (w Works) FileRates(ctx context.Context, categoryID int64) ([]FileRate, error) {
	rows, err := librarydb.New(w.store.Read()).ListCategoryFileRates(ctx, categoryID)
	if err != nil {
		return nil, fmt.Errorf("library: file rates of category %d: %w", categoryID, err)
	}
	rates := make([]FileRate, len(rows))
	for index, row := range rows {
		rates[index] = FileRate{
			MediaObjectID: row.MediaObjectID, WorkID: row.WorkID, Title: row.Title, MediaRef: row.MediaRef,
			SizeBytes: row.SizeBytes, DurationMs: row.DurationMs, OverallBitrate: row.OverallBitrate,
		}
	}
	return rates, nil
}

// externalIDsOfEditions reads the external ids of editions, one read per chunk, by edition.
func externalIDsOfEditions(ctx context.Context, queries *librarydb.Queries, editionIDs []int64) (map[int64][]librarydb.EditionExternalID, error) {
	byEdition := map[int64][]librarydb.EditionExternalID{}
	for chunk := range slices.Chunk(editionIDs, pendingChunk) {
		raw, err := json.Marshal(chunk)
		if err != nil {
			return nil, err
		}
		rows, err := queries.ListEditionExternalIDsOf(ctx, string(raw))
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			byEdition[row.EditionID] = append(byEdition[row.EditionID], row)
		}
	}
	return byEdition, nil
}

// externalIDsOfParts reads the external ids of parts, one read per chunk, by part.
func externalIDsOfParts(ctx context.Context, queries *librarydb.Queries, partIDs []int64) (map[int64][]librarydb.WorkPartExternalID, error) {
	byPart := map[int64][]librarydb.WorkPartExternalID{}
	for chunk := range slices.Chunk(partIDs, pendingChunk) {
		raw, err := json.Marshal(chunk)
		if err != nil {
			return nil, err
		}
		rows, err := queries.ListWorkPartExternalIDsOf(ctx, string(raw))
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			byPart[row.PartID] = append(byPart[row.PartID], row)
		}
	}
	return byPart, nil
}

func chapterCountOrUnknown(column sql.NullInt64) int64 {
	if !column.Valid {
		return -1
	}
	return column.Int64
}
