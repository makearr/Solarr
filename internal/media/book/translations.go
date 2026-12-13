package book

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strconv"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/metadata/hardcover"
	"github.com/makearr/Solarr/internal/metadata/openlibrary"
)

const (
	// translationChecksPerRun bounds the editions one refresh asks Open Library about.
	translationChecksPerRun = 20
	translationPageSize     = 200
)

// TranslationFolds folds a book that is a translation into the original the library already holds, so the translation
// is never a second wanted work: Open Library's edition record names the original title, and the merge is logged to be undone.
type TranslationFolds struct {
	Format   Format
	Identity library.Identity
	Source   interface {
		ByISBN(ctx context.Context, isbn string) (openlibrary.Edition, error)
	}
	// Editions lists an author's books with each edition's title and language; nil leaves such translations unfolded.
	Editions interface {
		AuthorEditions(ctx context.Context, name string) ([]hardcover.AuthorEdition, error)
	}
	// Languages are the languages the libraries read (ISO 639-1); empty means English.
	Languages func() []string
	// Patience remembers the books already looked at, so each is asked about once a day at most, then a week, then a month.
	Patience *jobs.Patience
	Logger   *slog.Logger
}

// Run asks about a bounded number of books and answers how many it folded.
func (t TranslationFolds) Run(ctx context.Context) (int, error) {
	folded, err := t.runByEdition(ctx)
	if err != nil {
		return folded, err
	}
	more, err := t.runByProviderEditions(ctx)
	return folded + more, err
}

func (t TranslationFolds) runByEdition(ctx context.Context) (int, error) {
	if t.Source == nil {
		return 0, nil
	}
	scope := "book.translations:" + t.Format.MediaType
	waiting, err := t.Patience.Waiting(ctx, scope)
	if err != nil {
		return 0, err
	}
	var after int64
	asked, folded := 0, 0
	for asked < translationChecksPerRun {
		page, err := t.Identity.WorksWithProviderID(ctx, t.Format.MediaType, t.Format.Provider(ProviderISBN), after, translationPageSize)
		if err != nil {
			return folded, err
		}
		for _, candidate := range page {
			after = candidate.WorkID
			if _, wait := waiting[strconv.FormatInt(candidate.WorkID, 10)]; wait || asked >= translationChecksPerRun {
				continue
			}
			asked++
			done, err := t.fold(ctx, candidate)
			if err != nil {
				t.Logger.Warn("translation check failed", slog.Int64("work_id", candidate.WorkID), slog.Any("error", err))
			}
			if done {
				folded++
			}
			if err := t.Patience.Failed(ctx, scope, []string{strconv.FormatInt(candidate.WorkID, 10)}); err != nil {
				return folded, err
			}
		}
		if len(page) < translationPageSize {
			break
		}
	}
	return folded, nil
}

func (t TranslationFolds) fold(ctx context.Context, candidate library.WorkWithProviderID) (bool, error) {
	edition, err := t.Source.ByISBN(ctx, candidate.ExternalID)
	if errors.Is(err, openlibrary.ErrNotFound) || (err == nil && !edition.IsTranslation()) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	original, found, err := t.original(ctx, candidate, edition)
	if err != nil || !found || original == candidate.WorkID {
		return false, err
	}
	if _, _, err := t.Identity.MergeWorkRevertibly(ctx, candidate.WorkID, original, "translation of the original"); err != nil {
		return false, err
	}
	return true, nil
}

// original finds the book a translation translates: by the title the edition names, else the one other book of the same
// author at the same place of a series (a translated edition often names no title, and its own series title differs).
func (t TranslationFolds) original(ctx context.Context, candidate library.WorkWithProviderID, edition openlibrary.Edition) (int64, bool, error) {
	if edition.TranslationOf != "" {
		if id, found, err := t.Identity.WorkByTitleAndLead(ctx, t.Format.MediaType, candidate.LeadPersonID, edition.TranslationOf); err != nil || found {
			return id, found, err
		}
	}
	return t.Identity.WorkAtSameSeriesPosition(ctx, t.Format.MediaType, candidate.LeadPersonID, candidate.WorkID)
}

// runByProviderEditions folds a work whose own record says nothing of being a translation (no language, no original, no
// series) by what other providers list for the author: its title is that of an edition, in a language the libraries do
// not read, of another book of the author's the library holds.
func (t TranslationFolds) runByProviderEditions(ctx context.Context) (int, error) {
	if t.Editions == nil {
		return 0, nil
	}
	scope := "book.translation_editions:" + t.Format.MediaType
	waiting, err := t.Patience.Waiting(ctx, scope)
	if err != nil {
		return 0, err
	}
	editions := map[string][]hardcover.AuthorEdition{}
	var after int64
	asked, folded := 0, 0
	for asked < translationChecksPerRun {
		page, err := t.Identity.LeadWorks(ctx, t.Format.MediaType, t.Format.Provider(ProviderISBN), after, translationPageSize)
		if err != nil {
			return folded, err
		}
		for _, candidate := range page {
			after = candidate.WorkID
			if _, wait := waiting[strconv.FormatInt(candidate.WorkID, 10)]; wait || asked >= translationChecksPerRun {
				continue
			}
			asked++
			listed, known := editions[candidate.LeadName]
			if !known {
				if listed, err = t.Editions.AuthorEditions(ctx, candidate.LeadName); err != nil {
					t.Logger.Warn("author editions not read", slog.Int64("work_id", candidate.WorkID), slog.Any("error", err))
					continue
				}
				editions[candidate.LeadName] = listed
			}
			done, err := t.foldByEditions(ctx, candidate, listed)
			if err != nil {
				t.Logger.Warn("translation check failed", slog.Int64("work_id", candidate.WorkID), slog.Any("error", err))
			}
			if done {
				folded++
			}
			if err := t.Patience.Failed(ctx, scope, []string{strconv.FormatInt(candidate.WorkID, 10)}); err != nil {
				return folded, err
			}
		}
		if len(page) < translationPageSize {
			break
		}
	}
	return folded, nil
}

func (t TranslationFolds) foldByEditions(ctx context.Context, candidate library.LeadWork, listed []hardcover.AuthorEdition) (bool, error) {
	read := []string{"en"}
	if t.Languages != nil {
		if languages := t.Languages(); len(languages) > 0 {
			read = languages
		}
	}
	// A registration group in a language the libraries read says the book is not a foreign edition.
	if hint := isbnLanguage(candidate.ExternalID); hint != "" && slices.Contains(read, hint) {
		return false, nil
	}
	title := foldTitle(candidate.Title)
	for _, edition := range listed {
		if edition.Language == "" || slices.Contains(read, edition.Language) || foldTitle(edition.Title) != title || foldTitle(edition.BookTitle) == title {
			continue
		}
		original, found, err := t.Identity.WorkByTitleAndLead(ctx, t.Format.MediaType, candidate.LeadPersonID, edition.BookTitle)
		if err != nil || !found || original == candidate.WorkID {
			continue
		}
		if _, _, err := t.Identity.MergeWorkRevertibly(ctx, candidate.WorkID, original, "translation of the original, by the editions another provider lists"); err != nil {
			return false, err
		}
		return true, nil
	}
	return false, nil
}
