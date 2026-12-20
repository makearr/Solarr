package book

import (
	"strings"
	"unicode"

	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/identify/parsebook"
)

// unverifiedConfidence is how sure a folder known only by its author and title is of being that book: far below any threshold.
const unverifiedConfidence = 0.1

// unverifiedOf is the local identity of a book no provider matched whose name reads an author and a title: the same
// author and title are the same work however often and wherever they are scanned. The title is how to show it.
func (f Format) unverifiedOf(read parsebook.Info) (model.ExternalID, string, bool) {
	title, author := strings.TrimSpace(read.Title), strings.TrimSpace(read.Author)
	if !strings.ContainsFunc(title, unicode.IsLetter) || !strings.ContainsFunc(author, unicode.IsLetter) {
		return model.ExternalID{}, "", false
	}
	return model.ExternalID{
		Provider: model.LocalProviderPrefix + f.MediaType, ExternalID: PersonKey(author) + "|" + parsebook.CleanTitle(title), Confidence: unverifiedConfidence,
	}, title, true
}
