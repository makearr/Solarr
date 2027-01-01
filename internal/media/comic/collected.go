package comic

import (
	"context"
	"regexp"
	"strconv"
	"strings"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/parsecomic"
)

// volumeTitle is what a provider calls the issues of a collected run: "Volume 3", "Book 2", "Tome 1".
var volumeTitle = regexp.MustCompile(`(?i)^\s*(?:vol(?:ume)?\.?|book|tome)\s*0*(\d+)\b`)

// volumeTitled says every issue of the series is titled as the volume of its number, so "v02" names issue 2 and not a
// second run.
func volumeTitled(parts []library.SeriesEpisode) bool {
	issues := 0
	for _, part := range parts {
		kind, number, _ := strings.Cut(part.MediaRef, ":")
		if kind != PartIssue {
			continue
		}
		m := volumeTitle.FindStringSubmatch(part.Title)
		if m == nil || m[1] != number {
			return false
		}
		issues++
	}
	return issues > 0
}

// volumeOf are the volumes a claim names and no issue or chapter.
func volumeOf(claim parsecomic.Claim) []int {
	var numbers []int
	if claim.Volume > 0 && claim.Chapter == "" && claim.IssueNumber == "" {
		for n := claim.Volume; n <= max(claim.Volume, claim.VolumeEnd) && n-claim.Volume < maxRange; n++ {
			numbers = append(numbers, n)
		}
	}
	return numbers
}

// collectedFormat says a series' stored format is of collected books, whatever their titles.
func collectedFormat(format string) bool {
	return format == FormatTradePaperbck || format == FormatHardcover || format == FormatOmnibus || format == FormatGraphicNovel
}

// collectedParts are the issues a file's volume number names in a series whose issues are its volumes; none otherwise.
func (s Service) collectedParts(ctx context.Context, categoryID, workID int64, claims []parsecomic.Claim) []library.PartKey {
	var numbers []int
	for _, claim := range claims {
		if numbers = volumeOf(claim); len(numbers) > 0 {
			break
		}
	}
	if len(numbers) == 0 || isMangaKind(s.kind(categoryID)) {
		return nil
	}
	detail, err := s.Reader.GetOf(ctx, MediaType, categoryID, workID, s.Clock.Now())
	if err != nil {
		s.warn("volumes", strconv.FormatInt(workID, 10), err)
		return nil
	}
	if !volumeTitled(detail.Episodes) && !collectedFormat(detail.Summary.Fields[FieldFormat]) {
		return nil
	}
	keys := make([]library.PartKey, 0, len(numbers))
	for _, number := range numbers {
		keys = append(keys, library.PartKey{MediaRef: PartIssue + ":" + strconv.Itoa(number)})
	}
	return keys
}
