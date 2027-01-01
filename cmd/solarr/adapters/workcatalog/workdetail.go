package workcatalog

import (
	"cmp"
	"context"
	"encoding/json"
	"maps"
	"path"
	"slices"
	"time"

	"github.com/makearr/Solarr/internal/acquiring/releasefacts"
	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/platform/paginate"
)

// WorkDetail satisfies apiserver.WorkDetailReader over library.Works.
type WorkDetail struct {
	Works library.Works
	Cold  library.Cold
	// Facets answers a media type's facets; nil shows none.
	Facets func(mediaType string) []library.WorkFacet
	// GroupLabel names a group of a media type's work; nil names it by its ref.
	GroupLabel func(mediaType, ref string) string
	// SearchStatus answers an album's last and next automatic search and why (F2); optional.
	SearchStatus func(ctx context.Context, itemID int64) (apiserver.WantedRow, error)
	// PartPosition places a part of a media type's work; nil numbers it by its ref.
	PartPosition func(mediaType, ref string) (section, number string)
	// Admits answers whether a library's maximum rating lets in a work admitting age; nil admits all.
	Admits func(categoryID, age int64) bool
	// Names answers what a work's library leads with instead of its own names; optional.
	Names func(ctx context.Context, workID int64, categoryIDs []int64) (library.PreferredNames, error)
	// RecordingProvider is the part id a preferred track name is keyed by.
	RecordingProvider string
}

func (a WorkDetail) GetWorkDetail(ctx context.Context, id int64) (apiserver.WorkDetailRow, error) {
	detail, err := a.Works.Detail(ctx, id)
	if err != nil {
		return apiserver.WorkDetailRow{}, err
	}

	externalIDs := make([]apiserver.ExternalIDRow, len(detail.ExternalIDs))
	for index, external := range detail.ExternalIDs {
		externalIDs[index] = apiserver.ExternalIDRow{Provider: external.Provider, ExternalID: external.ExternalID}
	}

	row := apiserver.WorkDetailRow{
		ID: detail.Work.ID, MediaType: detail.Work.MediaType, Title: detail.Work.CanonicalTitle,
		SortTitle:   detail.Work.SortTitle,
		OnDisk:      detail.OnDisk(),
		AddedAt:     time.Unix(detail.Work.AddedAt, 0),
		UpdatedAt:   time.Unix(detail.Work.UpdatedAt, 0),
		ExternalIDs: externalIDs,
		Editions:    editionRows(detail.Editions),
		PartCount:   int64(len(detail.Parts)),
		Credits:     creditRows(detail.Credits),
		Genres:      detail.Genres,
		Rating:      detail.Rating, RatingAge: detail.RatingAge,
		RootFolderIDs: detail.RootFolderIDs,
		CategoryIDs:   detail.CategoryIDs,
		Provisional:   detail.Provisional,
	}
	cold := a.Cold
	if row.Elsewhere, err = cold.Elsewhere(ctx, id); err != nil {
		return apiserver.WorkDetailRow{}, err
	}
	if a.Names != nil {
		names, err := a.Names(ctx, id, detail.CategoryIDs)
		if err != nil {
			return apiserver.WorkDetailRow{}, err
		}
		row.PreferredTitle, row.PreferredArtist = names.Album, names.Artist
	}
	for _, score := range detail.Scores {
		row.Scores = append(row.Scores, apiserver.ScoreRow(score))
	}
	for _, tag := range detail.Tags {
		row.Tags = append(row.Tags, apiserver.TagRef(tag))
	}
	for _, categoryID := range detail.CategoryIDs {
		row.AboveLimit = row.AboveLimit || a.Admits != nil && !a.Admits(categoryID, detail.RatingAge)
	}
	for _, organisation := range detail.Organisations {
		row.Organisations = append(row.Organisations, apiserver.WorkOrganisationRow{ID: organisation.ID, Name: organisation.Name, Role: organisation.Role})
	}
	for _, file := range detail.Files {
		row.Files = append(row.Files, PartFileRow(&file))
	}
	if detail.Work.Year.Valid {
		row.Year = &detail.Work.Year.Int64
	}
	if detail.Work.RuntimeMs.Valid {
		row.RuntimeMs = &detail.Work.RuntimeMs.Int64
	}
	if detail.Work.OriginalLanguage.Valid {
		row.Language = &detail.Work.OriginalLanguage.String
	}
	if detail.Work.Description.Valid {
		row.Description = &detail.Work.Description.String
	}
	if detail.Work.LeadPersonID.Valid {
		row.LeadID = detail.Work.LeadPersonID.Int64
	}
	if row.Pictures, err = a.Works.Pictures(ctx, id); err != nil {
		return apiserver.WorkDetailRow{}, err
	}
	if a.Facets != nil {
		values, err := a.Works.FacetValues(ctx, a.Facets(detail.Work.MediaType), []int64{id})
		if err != nil {
			return apiserver.WorkDetailRow{}, err
		}
		row.Facets = values[id]
	}
	for _, group := range detail.Groups {
		label := group.Ref
		if a.GroupLabel != nil {
			label = a.GroupLabel(detail.Work.MediaType, group.Ref)
		}
		row.Groups = append(row.Groups, apiserver.GroupRow{Ref: group.Ref, Label: label, Wanted: apiserver.WantedRow{
			ID: group.ID, Monitored: group.Monitored, RequiredCount: group.RequiredCount, PresentCount: group.PresentCount,
			State: group.State, LastSearchedAt: group.LastSearchedAt, AvailableFrom: group.AvailableFrom,
		}})
	}
	if detail.Wanted != nil {
		row.Wanted = &apiserver.WantedRow{
			ID: detail.Wanted.ID, Monitored: detail.Wanted.Monitored,
			RequiredCount: detail.Wanted.RequiredCount, PresentCount: detail.Wanted.PresentCount,
			State: detail.Wanted.State,
		}
		if a.SearchStatus != nil {
			status, err := a.SearchStatus(ctx, detail.Wanted.ID)
			if err != nil {
				return apiserver.WorkDetailRow{}, err
			}
			row.Wanted.LastSearchedAt, row.Wanted.NextSearchAt = status.LastSearchedAt, status.NextSearchAt
			row.Wanted.AutomaticSearch, row.Wanted.SearchCount = status.AutomaticSearch, status.SearchCount
		}
	}
	return row, nil
}

// WorkPlaces answers the root folders and libraries a work is in.
func (a WorkDetail) WorkPlaces(ctx context.Context, id int64) ([]int64, []int64, error) {
	return a.Works.Places(ctx, id)
}

// ListWorkParts maps one page of a work's parts.
func (a WorkDetail) ListWorkParts(ctx context.Context, id int64, group string, after paginate.TextCursor, limit int) ([]apiserver.PartRow, error) {
	mediaType, err := a.Works.MediaTypeOf(ctx, id)
	if err != nil {
		return nil, err
	}
	parts, err := a.Works.Parts(ctx, id, group, library.PartCursor{SortKey: after.Sort, ID: after.ID}, limit)
	if err != nil {
		return nil, err
	}
	rows := a.partRows(mediaType, parts)
	away, err := a.Cold.Refs(ctx, id)
	if err != nil {
		return nil, err
	}
	for index := range rows {
		rows[index].Elsewhere = rows[index].File == nil && !rows[index].Monitored && away[rows[index].MediaRef]
	}
	if a.Names == nil {
		return rows, nil
	}
	_, categoryIDs, err := a.Works.Places(ctx, id)
	if err != nil {
		return nil, err
	}
	names, err := a.Names(ctx, id, categoryIDs)
	if err != nil {
		return nil, err
	}
	a.nameParts(rows, names)
	return rows, nil
}

func (a WorkDetail) nameParts(rows []apiserver.PartRow, names library.PreferredNames) {
	for index, row := range rows {
		for _, id := range row.ExternalIDs {
			if id.Provider == a.RecordingProvider {
				rows[index].PreferredTitle = names.Tracks[id.ExternalID]
			}
		}
	}
}

func creditRows(from []library.Credit) []apiserver.CreditRow {
	rows := make([]apiserver.CreditRow, len(from))
	for index, credit := range from {
		rows[index] = apiserver.CreditRow{
			PersonID: credit.PersonID, PersonName: credit.Shown(), Role: credit.Role,
			Character: credit.Character, ImageURL: credit.ImageURL,
		}
	}
	return rows
}

func editionRows(from []library.EditionDetail) []apiserver.EditionRow {
	rows := make([]apiserver.EditionRow, len(from))
	for index, detail := range from {
		externalIDs := make([]apiserver.ExternalIDRow, len(detail.ExternalIDs))
		for j, external := range detail.ExternalIDs {
			externalIDs[j] = apiserver.ExternalIDRow{Provider: external.Provider, ExternalID: external.ExternalID}
		}

		row := apiserver.EditionRow{
			ID: detail.Edition.ID, Kind: detail.Edition.Kind, Label: detail.Edition.Label,
			IsDefault:   detail.Edition.IsDefault != 0,
			ExternalIDs: externalIDs, Disambiguation: detail.Disambiguation, Packaging: detail.Packaging,
			Language: detail.Language, Script: detail.Script,
		}
		if detail.Edition.Year.Valid {
			row.Year = &detail.Edition.Year.Int64
		}
		if detail.Edition.Format.Valid {
			row.Format = &detail.Edition.Format.String
		}
		if detail.Edition.CatalogueNumber.Valid {
			row.CatalogueNumber = &detail.Edition.CatalogueNumber.String
		}
		if detail.Edition.Barcode.Valid {
			row.Barcode = &detail.Edition.Barcode.String
		}
		if detail.Edition.RuntimeMs.Valid {
			row.RuntimeMs = &detail.Edition.RuntimeMs.Int64
		}
		rows[index] = row
	}
	return rows
}

func (a WorkDetail) partRows(mediaType string, from []library.PartDetail) []apiserver.PartRow {
	rows := make([]apiserver.PartRow, len(from))
	for index, detail := range from {
		externalIDs := make([]apiserver.ExternalIDRow, len(detail.ExternalIDs))
		for j, external := range detail.ExternalIDs {
			externalIDs[j] = apiserver.ExternalIDRow{Provider: external.Provider, ExternalID: external.ExternalID}
		}

		row := apiserver.PartRow{
			ID: detail.Part.ID, MediaRef: detail.Part.MediaRef, SortKey: detail.Part.SortKey,
			Monitored:   detail.Part.Monitored != 0,
			ExternalIDs: externalIDs, AltNumbers: detail.AltNumbers, Number: detail.Part.MediaRef,
			MediumTitle: detail.MediumTitle, ArtistCredit: detail.ArtistCredit,
		}
		if composed := detail.Composition; composed != nil {
			row.Composition = composed.Work
		}
		if a.PartPosition != nil {
			row.Section, row.Number = a.PartPosition(mediaType, detail.Part.MediaRef)
		}
		row.Rating, row.Votes = detail.Part.Rating.Float64, detail.Part.Votes.Int64
		if detail.Part.AvailableAt.Valid {
			row.AvailableAt = time.Unix(detail.Part.AvailableAt.Int64, 0)
		}
		row.AvailableBasis, row.AvailableConfidence = detail.Part.AvailableBasis, detail.Part.AvailableConfidence
		row.AvailableGrace = library.PartGrace(detail.Part.AvailableGrace, detail.Part.AvailableConfidence)
		for _, credit := range detail.Credits {
			row.Credits = append(row.Credits, apiserver.CreditRow{
				PersonID: credit.PersonID, PersonName: credit.Shown(), Role: credit.Role, Character: credit.Character,
			})
		}
		if detail.Wanted != nil {
			row.Wanted = &apiserver.WantedRow{
				ID: detail.Wanted.ID, Monitored: detail.Wanted.Monitored,
				RequiredCount: detail.Wanted.RequiredCount, PresentCount: detail.Wanted.PresentCount,
				State: detail.Wanted.State, LastSearchedAt: detail.Wanted.LastSearchedAt,
			}
		}
		if detail.InEdition != nil {
			row.InEdition = &apiserver.EditionLink{WorkID: detail.InEdition.WorkID, Title: detail.InEdition.Title}
		}
		if detail.Part.Title.Valid {
			row.Title = &detail.Part.Title.String
		}
		if detail.Part.RuntimeMs.Valid {
			row.RuntimeMs = &detail.Part.RuntimeMs.Int64
		}
		if detail.Part.Date.Valid {
			row.Date = &detail.Part.Date.String
		}
		if detail.File != nil {
			file := PartFileRow(detail.File)
			row.File = &file
		}
		rows[index] = row
	}
	return rows
}

// PartFileRow is the API's row of one file of a part.
func PartFileRow(file *library.PartFile) apiserver.PartFileRow {
	return apiserver.PartFileRow{
		MediaObjectID: file.MediaObjectID, AudioCodec: file.AudioCodec, VideoCodec: file.VideoCodec, Container: file.Container,
		BitrateKbps: file.BitrateKbps, Lossless: file.Lossless, Extension: file.Extension, RelPath: file.RelPath,
		SizeBytes: file.SizeBytes, Resolution: file.Resolution, HDR: file.HDR, AudioChannels: file.AudioChannels,
		VideoBitrateKbps: file.VideoBitrateKbps, AudioLanguages: file.AudioLanguages, Subtitles: file.Subtitles,
		FrameRate: file.FrameRate, CRF: file.CRF, HeightPx: file.HeightPx, DurationMs: file.DurationMs,
		PageCount: file.PageCount, PageShort: file.PageShort, PageLong: file.PageLong, ImageFormat: file.ImageFormat, ReleaseGroup: file.ReleaseGroup,
		ColourDepth: file.ColourDepth, ChapterCount: file.ChapterCount,
		Contradicted: contradicted(file),
	}
}

// contradicted is what a file's release name claims of its picture and sound that the probe does not bear out.
func contradicted(file *library.PartFile) []apiserver.NameContradiction {
	if file.Converted {
		return nil
	}
	var out []apiserver.NameContradiction
	for _, one := range releasefacts.Contradictions(cmp.Or(file.ReleaseTitle, path.Base(file.RelPath)), file.Resolution, file.VideoCodec, cmp.Or(file.VideoBitrateKbps, file.BitrateKbps)) {
		out = append(out, apiserver.NameContradiction{Field: one.Field, Claimed: one.Claimed, Measured: one.Measured})
	}
	// The probe's own record of an audio claim it found wrong.
	var recorded map[string]library.AttributeMismatch
	if json.Unmarshal([]byte(file.MismatchJSON), &recorded) == nil {
		for _, field := range slices.Sorted(maps.Keys(recorded)) {
			out = append(out, apiserver.NameContradiction{Field: field, Claimed: recorded[field].Claimed, Measured: recorded[field].Measured})
		}
	}
	return out
}

// WorkFileDetails maps a work's file paths and duplicate candidates.
func (a WorkDetail) WorkFileDetails(ctx context.Context, id int64) ([]apiserver.FileDetailRow, error) {
	details, err := a.Works.FileDetails(ctx, id)
	if err != nil {
		return nil, err
	}
	rows := make([]apiserver.FileDetailRow, len(details))
	for index, detail := range details {
		row := apiserver.FileDetailRow{MediaObjectID: detail.MediaObjectID, SameBytes: detail.SameBytes, SamePicture: detail.SamePicture}
		for _, place := range detail.Paths {
			row.Paths = append(row.Paths, apiserver.FilePathRow{RootFolderID: place.RootFolderID, RelPath: place.RelPath, LinkKind: place.LinkKind, Primary: place.Primary})
		}
		rows[index] = row
	}
	return rows, nil
}
