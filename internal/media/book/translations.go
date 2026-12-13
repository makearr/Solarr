package book

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strconv"
	"strings"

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
	// Editions looks an edition up by ISBN or exact title; nil leaves such translations unfolded.
	Editions interface {
		FindEditions(ctx context.Context, isbn, title string) ([]hardcover.AuthorEdition, error)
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
// series): another provider lists its ISBN or title as an edition of a different book of the same author that the
// library holds, in a language the libraries do not read.
func (t TranslationFolds) runByProviderEditions(ctx context.Context) (int, error) {
	if t.Editions == nil {
		return 0, nil
	}
	scope := "book.translation_editions:" + t.Format.MediaType
	waiting, err := t.Patience.Waiting(ctx, scope)
	if err != nil {
		return 0, err
	}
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
			done, err := t.foldByEditions(ctx, candidate)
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

func (t TranslationFolds) foldByEditions(ctx context.Context, candidate library.LeadWork) (bool, error) {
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
	listed, err := t.Editions.FindEditions(ctx, candidate.ExternalID, candidate.Title)
	if err != nil {
		return false, err
	}
	if len(listed) == 0 && candidate.ExternalID != "" {
		if listed, err = t.Editions.FindEditions(ctx, "", candidate.Title); err != nil {
			return false, err
		}
	}
	title := foldTitle(candidate.Title)
	for _, edition := range listed {
		book := foldTitle(edition.BookTitle)
		// An edition that carries its book's own title is no translation; a language the libraries read is none either.
		if book == title || foldTitle(edition.Title) == book || (edition.Language != "" && slices.Contains(read, edition.Language)) {
			continue
		}
		original, found, err := t.originalOf(ctx, candidate, edition)
		if err != nil {
			return false, err
		}
		if !found || original == candidate.WorkID {
			t.Logger.Debug("translation found but no held book matches", slog.Int64("work_id", candidate.WorkID))
			continue
		}
		if _, _, err := t.Identity.MergeWorkRevertibly(ctx, candidate.WorkID, original, "translation of the original, by the editions another provider lists"); err != nil {
			return false, err
		}
		t.Logger.Info("translation folded into its original", slog.Int64("work_id", candidate.WorkID), slog.Int64("into_work_id", original))
		return true, nil
	}
	return false, nil
}

// originalOf finds the held book an edition belongs to: by the provider's own book id, else by the book's title.
func (t TranslationFolds) originalOf(ctx context.Context, candidate library.LeadWork, edition hardcover.AuthorEdition) (int64, bool, error) {
	if edition.BookID > 0 {
		if id, found, err := t.Identity.WorkByExternalID(ctx, t.Format.Provider(ProviderHardcover), strconv.FormatInt(edition.BookID, 10)); err != nil || found {
			return id, found, err
		}
	}
	plain := strings.TrimSpace(trailingParenthetical.ReplaceAllString(typographicQuotes.Replace(edition.BookTitle), ""))
	for _, title := range []string{edition.BookTitle, plain} {
		if id, found, err := t.Identity.WorkByTitleAndLead(ctx, t.Format.MediaType, candidate.LeadPersonID, title); err != nil || found {
			return id, found, err
		}
	}
	return 0, false, nil
}
