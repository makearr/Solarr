package apiserver

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/api/authz"
	"github.com/makearr/Solarr/internal/db/settings"
)

// NearMissLister is the part of the works list that pages the wanted items whose releases were all refused.
type NearMissLister interface {
	NearMisses(ctx context.Context, filter WorksFilter, before NearMissCursor, limit int) ([]NearMissRow, error)
}

// NearMissRow is one such wanted item.
type NearMissRow struct {
	ItemID, WorkID, CategoryID int64
	// Group is empty for a whole work.
	Group, Title, Artist string
	SearchedAt           time.Time
}

// NearMissCursor is the last row of a page; the zero value asks for the first.
type NearMissCursor struct{ At, ItemID int64 }

const (
	// nearMissPage items are read a page, each with its own search's decisions, and nearMissReleases of those shown.
	nearMissPage, nearMissReleases = 20, 3
)

// ListNearMisses lists, over the works the caller's Wanted list holds, the items and their best refused releases.
func (s *Server) ListNearMisses(w http.ResponseWriter, r *http.Request, params gen.ListNearMissesParams) {
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	lister, ok := s.works.(NearMissLister)
	if !ok || s.candidateSearcher == nil {
		s.unavailable(w, "searching is not available")
		return
	}
	var before NearMissCursor
	if params.Cursor != nil {
		at, item, found := strings.Cut(*params.Cursor, ":")
		var atError, itemError error
		before.At, atError = strconv.ParseInt(at, 10, 64)
		before.ItemID, itemError = strconv.ParseInt(item, 10, 64)
		if !found || atError != nil || itemError != nil {
			s.badRequest(w, "that cursor is not one this list gave")
			return
		}
	}
	whole := params.WholeLibrary != nil && *params.WholeLibrary
	rootFolderIDs, categoryIDs, err := s.libraryVisibility(access, params.CategoryId, whole, settings.PermissionRead)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	rows, err := lister.NearMisses(r.Context(), WorksFilter{
		RootFolderIDs: rootFolderIDs, CategoryIDs: categoryIDs, Wanted: true, ExcludedTagIDs: blockedTagIDs(access),
		MediaTypes: s.libraryMediaTypes(params.CategoryId, whole), ViewerAge: viewerAgeOf(access),
	}, before, nearMissPage)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	// The interface maps over the list, so it is never null; a page may be empty and still have a next one.
	body := gen.NearMisses{Items: []gen.NearMiss{}}
	for _, row := range rows {
		scope := SearchScope{}
		if row.Group != "" {
			scope.Group = &row.Group
		}
		decisions, err := s.candidateSearcher.ListWorkCandidates(r.Context(), row.WorkID, scope)
		if err != nil {
			writeError(w, s.logger, err)
			return
		}
		releases := refusedReleases(decisions)
		// Old decisions are pruned; an item left with none has nothing to offer.
		if len(releases) == 0 {
			continue
		}
		body.Items = append(body.Items, gen.NearMiss{
			Artist: strPtr(row.Artist), CategoryId: row.CategoryID, Group: scope.Group, Releases: releases,
			SearchedAt: row.SearchedAt, Title: row.Title, WorkId: row.WorkID,
		})
	}
	if len(rows) == nearMissPage {
		last := rows[len(rows)-1]
		body.NextCursor = strPtr(fmt.Sprintf("%d:%d", last.SearchedAt.Unix(), last.ItemID))
	}
	writeJSON(w, s.logger, http.StatusOK, body)
}

// refusedReleases are the releases nearest to being taken, least wrong first and within that as the search ranked them.
// A release of another work, artist or episode is never recorded by a search, so none can be among them.
func refusedReleases(decisions []CandidateDecision) []gen.CandidateDecision {
	var views []gen.CandidateDecision
	for _, decision := range decisions {
		if view := candidateDecisionView(decision); view.Outcome != "ACCEPT" {
			views = append(views, view)
		}
	}
	slices.SortStableFunc(views, func(a, b gen.CandidateDecision) int {
		return cmp.Or(cmp.Compare(refusalWeight(a), refusalWeight(b)), cmp.Compare(len(a.Rejections), len(b.Rejections)))
	})
	return views[:min(len(views), nearMissReleases)]
}

// refusalWeight puts a release that gains nothing or is not to be trusted after one that missed a limit, blocklisted last.
func refusalWeight(view gen.CandidateDecision) int {
	switch {
	case view.Blocklisted != nil && *view.Blocklisted:
		return 2
	case slices.ContainsFunc(view.Rejections, func(rejection gen.Rejection) bool {
		return rejection.Rule == "upgrade" || rejection.Rule == "implausible-size"
	}):
		return 1
	}
	return 0
}
