package book

import (
	"context"
	"path"
	"slices"
	"strings"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/parsebook"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/media"
)

// preferredNarratorBonus ranks a reading by a wanted narrator first among equals in quality.
const preferredNarratorBonus = 100

// ruleNarrator names the score and the refusal of a preferred narrator.
const ruleNarrator = "narrator"

// readByOther says the held reading is known and by none of the narrators a person wants.
func readByOther(preferred, held []string) bool {
	return len(preferred) > 0 && len(held) > 0 && !slices.ContainsFunc(held, func(have string) bool {
		return slices.ContainsFunc(preferred, func(want string) bool { return parsebook.AuthorKey(want) == parsebook.AuthorKey(have) })
	})
}

// heardIn is who an arriving audiobook is read by, as far as its folder, file names and tags say: a wanted narrator
// when one is named (preferred), else whoever the words say.
func (p placing) heardIn(ctx context.Context, request batch.Request, files []inspect.File, preferred []string, facts FileNaming) (narrator string, wanted bool) {
	names := []string{path.Base(request.SourcePath)}
	for _, file := range files[:min(len(files), 3)] {
		names = append(names, file.RelPath)
	}
	var tagged, composer string
	if tags, read := p.config.Matcher.tagsOf(ctx, batch.MatchRequest{}, path.Join(request.SourcePath, files[0].RelPath), files[0].RelPath); read {
		tagged, composer = tags.First("narrator", "narratedby"), tags.First("composer")
	}
	others := []string{facts.Author, facts.Title}
	// A tag that holds the name says they read it.
	for _, tag := range []string{tagged, composer} {
		if at := slices.IndexFunc(preferred, func(name string) bool { return tag != "" && parsebook.AuthorKey(name) == parsebook.AuthorKey(tag) }); at >= 0 {
			return preferred[at], true
		}
	}
	for _, name := range names {
		if found, ok := parsebook.NamesNarrator(name, preferred, others); ok {
			return found, true
		}
	}
	if tagged != "" {
		return tagged, false
	}
	for _, name := range names {
		if said := parsebook.Narrator(name); said != "" && !strings.Contains(parsebook.CleanTitle(facts.Title), parsebook.CleanTitle(said)) {
			return said, false
		}
	}
	return "", false
}

// readingsAsked is how many recordings of one title are listed.
const readingsAsked = 15

// Narration is what an audiobook's page shows of its readers; a catalog that does not answer leaves the readings empty.
func (s Service) Narration(ctx context.Context, categoryID, workID int64) (media.Narration, error) {
	var out media.Narration
	var err error
	if out.Preferred, out.Held, err = s.Reader.Narrators(ctx, workID, RoleNarrator); err != nil {
		return out, err
	}
	basics, err := s.Reader.Basics(ctx, workID)
	if err != nil {
		return out, err
	}
	facts, err := NamingFacts(ctx, s.Reader, s.Format, categoryID, workID, s.Clock.Now())
	if err != nil {
		return out, err
	}
	author := facts.Author
	if author == unknownAuthor {
		author = ""
	}
	if s.Audible == nil {
		return out, nil
	}
	products, err := s.Audible.Search(ctx, basics.Title, author, readingsAsked)
	if err != nil {
		s.warn(settings.BookSourceAudible, basics.Title, err)
		return out, nil
	}
	for _, product := range products {
		// Another book of the author answers the same words.
		if !sameTitle(product.Title, basics.Title) {
			continue
		}
		reading := media.Reading{ID: product.ASIN, Title: product.Title, Language: languageCode(product.Language), RuntimeMin: product.RuntimeMin,
			Abridged: strings.EqualFold(product.FormatType, "abridged")}
		for _, narrator := range product.Narrators {
			reading.Narrators = append(reading.Narrators, narrator.Name)
			reading.Synthetic = reading.Synthetic || syntheticVoice(narrator.Name)
		}
		// A recording that names nobody is a podcast about the book, and nothing could be ticked.
		if len(reading.Narrators) > 0 {
			out.Readings = append(out.Readings, reading)
		}
	}
	return out, nil
}

// HasNarrators implements media.Narrating: only a format kept by folder is read aloud.
func (m Module) HasNarrators() bool { return m.Format.ByFolder }

// Narration implements media.Narrating.
func (m Module) Narration(ctx context.Context, categoryID, workID int64) (media.Narration, error) {
	return m.Service.Narration(ctx, categoryID, workID)
}
