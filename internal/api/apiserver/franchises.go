package apiserver

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/api/authz"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/paginate"
)

// Franchises are a library's collections: the groups a provider puts works in (a movie's collection, a series with its
// spin-offs) and the ones people make by hand.
type Franchises interface {
	// List answers one page over the collections of the libraries named, by name then id.
	List(ctx context.Context, categoryIDs []int64, after paginate.TextCursor, limit int) ([]gen.Franchise, error)
	// OfWork lists the collections of the library a work is part of.
	OfWork(ctx context.Context, categoryID, workID int64) ([]gen.Franchise, error)
	// Get answers one collection with every work of it, those the library lacks included.
	Get(ctx context.Context, categoryID, franchiseID int64) (gen.Franchise, error)
	// Create makes an empty collection by hand.
	Create(ctx context.Context, categoryID int64, name string) (gen.Franchise, error)
	// Rename, Delete, AddMember and RemoveMember answer ErrFranchiseNotEditable for a provider's collection.
	Rename(ctx context.Context, categoryID, franchiseID int64, name string) error
	Delete(ctx context.Context, categoryID, franchiseID int64) error
	AddMember(ctx context.Context, categoryID, franchiseID, workID int64) error
	RemoveMember(ctx context.Context, categoryID, franchiseID, workID int64) error
	// Monitor answers how many works following the franchise added; ErrNoFranchise for an id that is none.
	Monitor(ctx context.Context, categoryID, franchiseID int64, monitored bool) (int, error)
	// Link and Unlink join a collection with one of another library, or part them.
	Link(ctx context.Context, categoryID, franchiseID, otherCategoryID, otherID int64) error
	Unlink(ctx context.Context, categoryID, franchiseID, otherID int64) error
	// Duplicates finds the library's duplicate collections and, when apply, merges them; it answers the groups.
	Duplicates(ctx context.Context, categoryID int64, apply bool) ([]gen.FranchiseDuplicateGroup, error)
	// AbsentKeys answers, per collection, "provider:id" of the works it was counted to lack.
	AbsentKeys(ctx context.Context, ids []int64) (map[int64][]string, error)
}

// ErrNoFranchise is an id that is no franchise, or a library whose type has none.
var ErrNoFranchise = errors.New("apiserver: no such franchise")

// ErrFranchiseNotEditable is a collection a provider names: only hand-made ones are renamed, deleted or filled by hand.
var ErrFranchiseNotEditable = errors.New("apiserver: a provider's collection cannot be changed by hand")

// CanReadLibrary says whether the caller of ctx may read a library; a context with no caller (an internal call) may read all.
func CanReadLibrary(ctx context.Context, categoryID int64) bool {
	access, err := authz.FromContext(ctx)
	if err != nil {
		return true
	}
	return access.Require(categoryID, settings.PermissionRead) == nil
}

func (s *Server) writeFranchiseError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrNoFranchise):
		s.notFound(w, "no such collection")
	case errors.Is(err, ErrFranchiseNotEditable):
		writeProblem(w, s.logger, http.StatusConflict, TypeConflict, "Conflict", "only a collection made by hand can be changed")
	default:
		writeError(w, s.logger, err)
	}
}

// franchiseCategory finds the library for a read (read permission) or a change (manage).
func (s *Server) franchiseCategory(w http.ResponseWriter, r *http.Request, categoryID int64, permission settings.Permission) (settings.Category, bool) {
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return settings.Category{}, false
	}
	category, err := access.Category(categoryID, permission)
	if err != nil {
		writeError(w, s.logger, err)
		return settings.Category{}, false
	}
	if s.franchises == nil {
		s.notFound(w, "this library has no collections")
		return settings.Category{}, false
	}
	return category, true
}

// ListFranchises answers a library's collections with the works of each it holds.
func (s *Server) ListFranchises(w http.ResponseWriter, r *http.Request, params gen.ListFranchisesParams) {
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	category, err := access.Category(params.CategoryId, settings.PermissionRead)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	after, limit, ok := s.pageRequest(w, params.Cursor, params.Limit)
	if !ok {
		return
	}
	members := s.listedMembers(access, category, derefOr(params.WholeLibrary, false))
	franchises := []gen.Franchise{}
	if s.franchises != nil {
		if franchises, err = s.franchises.List(r.Context(), categoryIDsOf(members), after, limit+1); err != nil {
			s.writeFranchiseError(w, err)
			return
		}
	}
	franchises, next := cutPage(franchises, limit, func(franchise gen.Franchise) paginate.TextCursor {
		return paginate.TextCursor{Sort: franchise.Name, ID: franchise.Id}
	})
	ignored, err := s.ignoredAcross(r.Context(), members)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	if len(ignored) > 0 && len(franchises) > 0 {
		if err := s.uncountIgnored(r.Context(), franchises, ignored); err != nil {
			writeError(w, s.logger, err)
			return
		}
	}
	for i := range franchises {
		franchises[i] = s.withoutKeptMembers(r.Context(), access, withoutIgnoredMembers(franchises[i], ignored))
	}
	writeJSON(w, s.logger, http.StatusOK, struct {
		Franchises []gen.Franchise `json:"franchises"`
		NextCursor *string         `json:"next_cursor,omitempty"`
	}{franchises, next})
}

// uncountIgnored takes the ignored works a listed collection lacks off its count, as its page does by leaving them out.
func (s *Server) uncountIgnored(ctx context.Context, franchises []gen.Franchise, ignored map[string]bool) error {
	ids := make([]int64, len(franchises))
	for i, franchise := range franchises {
		ids[i] = franchise.Id
	}
	absent, err := s.franchises.AbsentKeys(ctx, ids)
	if err != nil {
		return err
	}
	for i := range franchises {
		for _, key := range absent[franchises[i].Id] {
			if ignored[key] {
				uncount(&franchises[i])
			}
		}
	}
	return nil
}

func uncount(franchise *gen.Franchise) {
	if franchise.Total != nil && *franchise.Total > 0 {
		total := *franchise.Total - 1
		franchise.Total = &total
	}
}

// withoutIgnoredMembers leaves out the works the library lacks that the caller ignores; a held work stays.
func withoutIgnoredMembers(franchise gen.Franchise, ignored map[string]bool) gen.Franchise {
	if len(ignored) == 0 {
		return franchise
	}
	kept := make([]gen.FranchiseMember, 0, len(franchise.Members))
	for _, member := range franchise.Members {
		if member.WorkId == nil && member.Provider != nil && member.ExternalId != nil && ignored[ignoredKey(*member.Provider, *member.ExternalId)] {
			uncount(&franchise)
			continue
		}
		kept = append(kept, member)
	}
	franchise.Members = kept
	return franchise
}

// ListWorkFranchises answers the collections a work is part of.
func (s *Server) ListWorkFranchises(w http.ResponseWriter, r *http.Request, id int64, params gen.ListWorkFranchisesParams) {
	category, ok := s.franchiseCategory(w, r, params.CategoryId, settings.PermissionRead)
	if !ok {
		return
	}
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	if s.keptFromWork(r.Context(), access, id) {
		s.notFound(w, "no such work")
		return
	}
	franchises, err := s.franchises.OfWork(r.Context(), category.ID, id)
	if err != nil {
		s.writeFranchiseError(w, err)
		return
	}
	for i := range franchises {
		franchises[i] = s.withoutKeptMembers(r.Context(), access, franchises[i])
	}
	writeJSON(w, s.logger, http.StatusOK, struct {
		Franchises []gen.Franchise `json:"franchises"`
	}{franchises})
}

// withoutKeptMembers leaves out the held works the account's age limit and blocked tags keep from it.
func (s *Server) withoutKeptMembers(ctx context.Context, access authz.Access, franchise gen.Franchise) gen.Franchise {
	if !viewerRestricted(access) {
		return franchise
	}
	franchise.Members = onlyViewable(ctx, s, access, franchise.Members, func(member gen.FranchiseMember) int64 { return derefOr(member.WorkId, 0) })
	return franchise
}

// GetFranchise answers one collection with every work of it, those the library lacks included.
func (s *Server) GetFranchise(w http.ResponseWriter, r *http.Request, id int64, params gen.GetFranchiseParams) {
	category, ok := s.franchiseCategory(w, r, params.CategoryId, settings.PermissionRead)
	if !ok {
		return
	}
	franchise, err := s.franchises.Get(r.Context(), category.ID, id)
	if err != nil {
		s.writeFranchiseError(w, err)
		return
	}
	if access, err := authz.FromContext(r.Context()); err == nil && franchise.Links != nil {
		readable := (*franchise.Links)[:0]
		for _, link := range *franchise.Links {
			if _, err := access.Category(link.CategoryId, settings.PermissionRead); err == nil {
				readable = append(readable, link)
			}
		}
		franchise.Links = &readable
	}
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	ignored, err := s.ignoredIn(r.Context(), category.MediaType)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	writeJSON(w, s.logger, http.StatusOK, s.withoutKeptMembers(r.Context(), access, withoutIgnoredMembers(franchise, ignored)))
}

// CreateFranchise makes an empty collection by hand.
func (s *Server) CreateFranchise(w http.ResponseWriter, r *http.Request) {
	var body gen.CreateFranchiseJSONRequestBody
	if !s.decodeBody(w, r, maxUserBody, &body, "expected category_id and a name") {
		return
	}
	if strings.TrimSpace(body.Name) == "" {
		s.badRequest(w, "expected category_id and a name")
		return
	}
	category, ok := s.franchiseCategory(w, r, body.CategoryId, settings.PermissionManage)
	if !ok {
		return
	}
	franchise, err := s.franchises.Create(r.Context(), category.ID, strings.TrimSpace(body.Name))
	if err != nil {
		s.writeFranchiseError(w, err)
		return
	}
	writeJSON(w, s.logger, http.StatusCreated, franchise)
}

// RenameFranchise renames a collection made by hand.
func (s *Server) RenameFranchise(w http.ResponseWriter, r *http.Request, id int64, params gen.RenameFranchiseParams) {
	var body gen.RenameFranchiseJSONRequestBody
	if !s.decodeBody(w, r, maxUserBody, &body, "expected a name") {
		return
	}
	if strings.TrimSpace(body.Name) == "" {
		s.badRequest(w, "expected a name")
		return
	}
	category, ok := s.franchiseCategory(w, r, params.CategoryId, settings.PermissionManage)
	if !ok {
		return
	}
	if err := s.franchises.Rename(r.Context(), category.ID, id, strings.TrimSpace(body.Name)); err != nil {
		s.writeFranchiseError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// DeleteFranchise deletes a collection made by hand; the works in it stay.
func (s *Server) DeleteFranchise(w http.ResponseWriter, r *http.Request, id int64, params gen.DeleteFranchiseParams) {
	category, ok := s.franchiseCategory(w, r, params.CategoryId, settings.PermissionManage)
	if !ok {
		return
	}
	if err := s.franchises.Delete(r.Context(), category.ID, id); err != nil {
		s.writeFranchiseError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// AddFranchiseMember puts a work in a collection made by hand.
func (s *Server) AddFranchiseMember(w http.ResponseWriter, r *http.Request, id, workID int64, params gen.AddFranchiseMemberParams) {
	category, ok := s.franchiseCategory(w, r, params.CategoryId, settings.PermissionManage)
	if !ok {
		return
	}
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	// The work joins the collection, so it must be one the caller manages too.
	if !s.workPermitted(w, r, access, workID, settings.PermissionManage) {
		return
	}
	if err := s.franchises.AddMember(r.Context(), category.ID, id, workID); err != nil {
		s.writeFranchiseError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// RemoveFranchiseMember takes a work out of a collection made by hand.
func (s *Server) RemoveFranchiseMember(w http.ResponseWriter, r *http.Request, id, workID int64, params gen.RemoveFranchiseMemberParams) {
	category, ok := s.franchiseCategory(w, r, params.CategoryId, settings.PermissionManage)
	if !ok {
		return
	}
	if err := s.franchises.RemoveMember(r.Context(), category.ID, id, workID); err != nil {
		s.writeFranchiseError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// MonitorFranchise follows or stops following a franchise; the person needs to manage the library.
func (s *Server) MonitorFranchise(w http.ResponseWriter, r *http.Request, id int64) {
	var body gen.MonitorFranchiseJSONRequestBody
	if !s.decodeBody(w, r, maxUserBody, &body, "expected category_id and monitored") {
		return
	}
	category, ok := s.franchiseCategory(w, r, body.CategoryId, settings.PermissionManage)
	if !ok {
		return
	}
	added, err := s.franchises.Monitor(r.Context(), category.ID, id, body.Monitored)
	if err != nil {
		s.writeFranchiseError(w, err)
		return
	}
	writeJSON(w, s.logger, http.StatusOK, struct {
		Added int `json:"added"`
	}{added})
}

func parseFranchiseIDs(r *http.Request, names ...string) ([]int64, bool) {
	ids := make([]int64, len(names))
	for index, name := range names {
		id, err := strconv.ParseInt(chi.URLParam(r, name), 10, 64)
		if err != nil {
			return nil, false
		}
		ids[index] = id
	}
	return ids, true
}

func (s *Server) franchiseRoute(handle func(w http.ResponseWriter, r *http.Request, id int64, category int64)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ids, ok := parseFranchiseIDs(r, "id")
		category, err := strconv.ParseInt(r.URL.Query().Get("category_id"), 10, 64)
		if !ok || err != nil {
			s.badRequest(w, "the id and category_id must be numbers")
			return
		}
		handle(w, r, ids[0], category)
	}
}

func (s *Server) routeListFranchises(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.URL.Query().Get("category_id"), 10, 64)
	if err != nil {
		s.badRequest(w, "category_id must be a number")
		return
	}
	cursor, limit := pageParams(r)
	s.ListFranchises(w, r, gen.ListFranchisesParams{CategoryId: id, WholeLibrary: boolParam(r, "whole_library"), Cursor: cursor, Limit: limit})
}

func (s *Server) routeGetFranchise(w http.ResponseWriter, r *http.Request) {
	s.franchiseRoute(func(w http.ResponseWriter, r *http.Request, id, category int64) {
		s.GetFranchise(w, r, id, gen.GetFranchiseParams{CategoryId: category})
	})(w, r)
}

func (s *Server) routeListWorkFranchises(w http.ResponseWriter, r *http.Request) {
	s.franchiseRoute(func(w http.ResponseWriter, r *http.Request, id, category int64) {
		s.ListWorkFranchises(w, r, id, gen.ListWorkFranchisesParams{CategoryId: category})
	})(w, r)
}

func (s *Server) routeRenameFranchise(w http.ResponseWriter, r *http.Request) {
	s.franchiseRoute(func(w http.ResponseWriter, r *http.Request, id, category int64) {
		s.RenameFranchise(w, r, id, gen.RenameFranchiseParams{CategoryId: category})
	})(w, r)
}

func (s *Server) routeDeleteFranchise(w http.ResponseWriter, r *http.Request) {
	s.franchiseRoute(func(w http.ResponseWriter, r *http.Request, id, category int64) {
		s.DeleteFranchise(w, r, id, gen.DeleteFranchiseParams{CategoryId: category})
	})(w, r)
}

func (s *Server) routeFranchiseMember(add bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ids, ok := parseFranchiseIDs(r, "id", "workId")
		category, err := strconv.ParseInt(r.URL.Query().Get("category_id"), 10, 64)
		if !ok || err != nil {
			s.badRequest(w, "the ids and category_id must be numbers")
			return
		}
		if add {
			s.AddFranchiseMember(w, r, ids[0], ids[1], gen.AddFranchiseMemberParams{CategoryId: category})
		} else {
			s.RemoveFranchiseMember(w, r, ids[0], ids[1], gen.RemoveFranchiseMemberParams{CategoryId: category})
		}
	}
}

func (s *Server) routeMonitorFranchise(w http.ResponseWriter, r *http.Request) {
	ids, ok := parseFranchiseIDs(r, "id")
	if !ok {
		s.badRequest(w, "an id must be a number")
		return
	}
	s.MonitorFranchise(w, r, ids[0])
}

// LinkFranchise links a collection with one of another library.
func (s *Server) LinkFranchise(w http.ResponseWriter, r *http.Request, id int64) {
	var body gen.LinkFranchiseJSONRequestBody
	if !s.decodeBody(w, r, maxUserBody, &body, "expected category_id, other_id and other_category_id") {
		return
	}
	category, ok := s.franchiseCategory(w, r, body.CategoryId, settings.PermissionManage)
	if !ok {
		return
	}
	other, ok := s.franchiseCategory(w, r, body.OtherCategoryId, settings.PermissionManage)
	if !ok {
		return
	}
	if err := s.franchises.Link(r.Context(), category.ID, id, other.ID, body.OtherId); err != nil {
		s.writeFranchiseError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// UnlinkFranchise takes the link with another collection away.
func (s *Server) UnlinkFranchise(w http.ResponseWriter, r *http.Request, id int64, params gen.UnlinkFranchiseParams) {
	category, ok := s.franchiseCategory(w, r, params.CategoryId, settings.PermissionManage)
	if !ok {
		return
	}
	if err := s.franchises.Unlink(r.Context(), category.ID, id, params.OtherId); err != nil {
		s.writeFranchiseError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// MergeDuplicateFranchises lists a library's duplicate collections and, when asked, merges each group.
func (s *Server) MergeDuplicateFranchises(w http.ResponseWriter, r *http.Request) {
	var body gen.MergeDuplicateFranchisesJSONRequestBody
	if !s.decodeBody(w, r, maxUserBody, &body, "expected category_id and apply") {
		return
	}
	category, ok := s.franchiseCategory(w, r, body.CategoryId, settings.PermissionManage)
	if !ok {
		return
	}
	groups, err := s.franchises.Duplicates(r.Context(), category.ID, body.Apply)
	if err != nil {
		s.writeFranchiseError(w, err)
		return
	}
	merged := 0
	if body.Apply {
		for _, group := range groups {
			merged += len(group.Merge)
		}
	}
	writeJSON(w, s.logger, http.StatusOK, struct {
		Groups []gen.FranchiseDuplicateGroup `json:"groups"`
		Merged int                           `json:"merged"`
	}{groups, merged})
}

func (s *Server) routeUnlinkFranchise(w http.ResponseWriter, r *http.Request) {
	ids, ok := parseFranchiseIDs(r, "id")
	category, categoryErr := strconv.ParseInt(r.URL.Query().Get("category_id"), 10, 64)
	other, otherErr := strconv.ParseInt(r.URL.Query().Get("other_id"), 10, 64)
	if !ok || categoryErr != nil || otherErr != nil {
		s.badRequest(w, "the id, category_id and other_id must be numbers")
		return
	}
	s.UnlinkFranchise(w, r, ids[0], gen.UnlinkFranchiseParams{CategoryId: category, OtherId: other})
}
