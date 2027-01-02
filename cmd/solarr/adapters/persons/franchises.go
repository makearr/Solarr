package persons

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/makearr/Solarr/cmd/solarr/adapters/settingsview"
	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/paginate"
	"github.com/makearr/Solarr/internal/service/franchisefacts"
)

// LibraryFranchises implements apiserver.Franchises: collections are one table for every media type, the provider's
// part (what a franchise lacks, its picture, following it) comes from the media type when it has one.
type LibraryFranchises struct {
	Cache    *settings.Cache
	Registry *media.Registry
	Store    library.Franchises
	Clock    clock.Clock
	// MonitorWork monitors a member of a hand-made collection; nil offers no monitoring of one.
	MonitorWork func(ctx context.Context, workID int64) error
}

func (a LibraryFranchises) category(categoryID int64) (settings.Category, error) {
	category, ok := a.Cache.Snapshot().Category(categoryID)
	if !ok {
		return settings.Category{}, apiserver.ErrNoFranchise
	}
	return category, nil
}

func (a LibraryFranchises) capability(category settings.Category) (media.Franchising, bool) {
	return media.Capability[media.Franchising](a.Registry, media.Key(category.MediaType))
}

// List implements apiserver.Franchises.
func (a LibraryFranchises) List(ctx context.Context, categoryIDs []int64, after paginate.TextCursor, limit int) ([]gen.Franchise, error) {
	var scopes []library.FranchiseScope
	for _, id := range categoryIDs {
		if category, err := a.category(id); err == nil {
			scopes = append(scopes, library.FranchiseScope{MediaType: category.MediaType, CategoryID: id})
		}
	}
	if len(scopes) == 0 {
		return []gen.Franchise{}, nil
	}
	rows, err := a.Store.PageIn(ctx, scopes, after, limit)
	if err != nil {
		return nil, err
	}
	linked, err := a.Store.LinkedCountsByCollection(ctx)
	if err != nil {
		return nil, err
	}
	views := make([]gen.Franchise, len(rows))
	for index, row := range rows {
		if row.PosterURL == "" {
			row.PosterURL = firstPoster(row.Members)
		}
		views[index] = franchiseView(row, nil, a.Clock.Now())
		if counts, ok := linked[row.ID]; ok {
			views[index].LinkedHeld, views[index].LinkedTotal = &counts.Held, &counts.Total
		}
	}
	return views, nil
}

// OfWork implements apiserver.Franchises.
func (a LibraryFranchises) OfWork(ctx context.Context, categoryID, workID int64) ([]gen.Franchise, error) {
	category, err := a.category(categoryID)
	if err != nil {
		return nil, err
	}
	rows, err := a.Store.OfWork(ctx, category.MediaType, categoryID, workID)
	if err != nil {
		return nil, err
	}
	views := []gen.Franchise{}
	for _, row := range rows {
		if !slices.ContainsFunc(row.Members, func(member library.FranchiseMember) bool { return member.WorkID == workID }) {
			continue
		}
		if row.PosterURL == "" {
			row.PosterURL = firstPoster(row.Members)
		}
		views = append(views, franchiseView(row, nil, a.Clock.Now()))
	}
	return views, nil
}

// AbsentKeys implements apiserver.Franchises.
func (a LibraryFranchises) AbsentKeys(ctx context.Context, ids []int64) (map[int64][]string, error) {
	return a.Store.AbsentKeys(ctx, ids)
}

// Get implements apiserver.Franchises.
func (a LibraryFranchises) Get(ctx context.Context, categoryID, franchiseID int64) (gen.Franchise, error) {
	category, err := a.category(categoryID)
	if err != nil {
		return gen.Franchise{}, err
	}
	one, found, err := a.Store.One(ctx, category.MediaType, categoryID, franchiseID)
	if err != nil {
		return gen.Franchise{}, err
	}
	if found {
		row := one
		var missing []media.FranchiseMember
		if provider, ok := a.capability(category); ok && row.Kind == library.FranchiseKind {
			if missing, err = provider.MissingFranchiseMembers(ctx, categoryID, franchiseID); err != nil && !errors.Is(err, media.ErrNotWired) {
				return gen.Franchise{}, err
			}
		}
		// Counted here as the facts pass counts, so the list says what the page says.
		if missing != nil {
			if row.Total, err = a.Store.SetAbsent(ctx, row.ID, len(row.Members), franchisefacts.Absent(missing)); err != nil {
				return gen.Franchise{}, err
			}
			row.Counted = true
		}
		detail, err := a.Store.Get(ctx, franchiseID)
		if err != nil {
			return gen.Franchise{}, err
		}
		row.Description, row.Author, row.ExternalIDs = detail.Description, detail.Author, detail.ExternalIDs
		view := franchiseView(row, missing, a.Clock.Now())
		origins, err := a.Store.MemberOrigins(ctx, franchiseID)
		if err != nil {
			return gen.Franchise{}, err
		}
		for index, member := range view.Members {
			if origin, ok := origins[derefInt64(member.WorkId)]; ok {
				reason := gen.FranchiseMemberOriginReason(origin.Reason)
				view.Members[index].OriginReason = &reason
				settingsview.SetString(&view.Members[index].OriginDetail, origin.Detail)
			}
		}
		links, err := a.linksOf(ctx, franchiseID)
		if err != nil {
			return gen.Franchise{}, err
		}
		if len(links) > 0 {
			view.Links = &links
			var held, total int
			for _, link := range links {
				linkHeld := len(slices.DeleteFunc(slices.Clone(link.Members), func(member gen.FranchiseMember) bool { return member.WorkId == nil }))
				held += linkHeld
				total += len(link.Members)
			}
			view.LinkedHeld, view.LinkedTotal = &held, &total
		}
		return view, nil
	}
	return gen.Franchise{}, apiserver.ErrNoFranchise
}

// linksOf shows each collection linked with one in every readable library of its media type that lists it, with the works
// held there and those that media type lacks, and why they are linked.
func (a LibraryFranchises) linksOf(ctx context.Context, franchiseID int64) ([]gen.FranchiseLink, error) {
	linked, err := a.Store.Links(ctx, franchiseID)
	if err != nil {
		return nil, err
	}
	var links []gen.FranchiseLink
	for _, one := range linked {
		place, err := a.Store.PlaceOf(ctx, one.OtherID)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		shown := false
		var first *settings.Category
		for _, category := range a.Cache.Snapshot().Categories() {
			if category.MediaType != place.MediaType || !apiserver.CanReadLibrary(ctx, category.ID) {
				continue
			}
			if first == nil || category.ID == place.CategoryID {
				first = &category
			}
			row, listed, err := a.Store.One(ctx, place.MediaType, category.ID, one.OtherID)
			if err != nil {
				return nil, err
			}
			if listed && len(row.Members) > 0 {
				links = append(links, a.linkView(ctx, one, category, row))
				shown = true
			}
		}
		if !shown && first != nil {
			row, err := a.Store.Get(ctx, one.OtherID)
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			if err != nil {
				return nil, err
			}
			links = append(links, a.linkView(ctx, one, *first, row))
		}
	}
	return links, nil
}

// linkView maps a linked collection as one library shows it; what its media type lacks is best effort, as a provider may be down.
func (a LibraryFranchises) linkView(ctx context.Context, link library.CollectionLink, category settings.Category, row library.FranchiseRow) gen.FranchiseLink {
	var missing []media.FranchiseMember
	if provider, ok := a.capability(category); ok && row.Kind == library.FranchiseKind {
		missing, _ = provider.MissingFranchiseMembers(ctx, category.ID, row.ID)
	}
	view := franchiseView(row, missing, a.Clock.Now())
	out := gen.FranchiseLink{Id: row.ID, CategoryId: category.ID, Name: row.Name, Members: view.Members}
	settingsview.SetString(&out.LibraryName, category.Name)
	settingsview.SetString(&out.Detail, link.Detail)
	if link.Reason != "" {
		reason := gen.FranchiseLinkReason(link.Reason)
		out.Reason = &reason
	}
	return out
}

// Link implements apiserver.Franchises: both collections must be listed by their libraries.
func (a LibraryFranchises) Link(ctx context.Context, categoryID, franchiseID, otherCategoryID, otherID int64) error {
	if err := a.inLibrary(ctx, categoryID, franchiseID); err != nil {
		return err
	}
	if err := a.inLibrary(ctx, otherCategoryID, otherID); err != nil {
		return err
	}
	return a.Store.LinkCollections(ctx, franchiseID, otherID)
}

// Unlink implements apiserver.Franchises.
func (a LibraryFranchises) Unlink(ctx context.Context, categoryID, franchiseID, otherID int64) error {
	if err := a.inLibrary(ctx, categoryID, franchiseID); err != nil {
		return err
	}
	return a.Store.UnlinkCollections(ctx, franchiseID, otherID)
}

// Duplicates implements apiserver.Franchises.
func (a LibraryFranchises) Duplicates(ctx context.Context, categoryID int64, apply bool) ([]gen.FranchiseDuplicateGroup, error) {
	category, err := a.category(categoryID)
	if err != nil {
		return nil, err
	}
	rows, err := a.Store.InCategory(ctx, category.MediaType, categoryID)
	if err != nil {
		return nil, err
	}
	merges, err := a.Store.DuplicateMerges(ctx, category.MediaType, categoryID)
	if err != nil {
		return nil, err
	}
	shown := func(id int64) gen.FranchiseDuplicate {
		for _, row := range rows {
			if row.ID == id {
				return gen.FranchiseDuplicate{Id: id, Name: row.Name, Works: len(row.Members)}
			}
		}
		return gen.FranchiseDuplicate{Id: id}
	}
	groups := make([]gen.FranchiseDuplicateGroup, len(merges))
	for index, merge := range merges {
		groups[index] = gen.FranchiseDuplicateGroup{Keep: shown(merge.Keep), Merge: make([]gen.FranchiseDuplicate, len(merge.Drop))}
		for at, id := range merge.Drop {
			groups[index].Merge[at] = shown(id)
		}
	}
	if apply {
		return groups, a.Store.MergeDuplicates(ctx, merges)
	}
	return groups, nil
}

// Create implements apiserver.Franchises.
func (a LibraryFranchises) Create(ctx context.Context, categoryID int64, name string) (gen.Franchise, error) {
	category, err := a.category(categoryID)
	if err != nil {
		return gen.Franchise{}, err
	}
	id, err := a.Store.Create(ctx, category.MediaType, categoryID, name)
	if err != nil {
		return gen.Franchise{}, err
	}
	return franchiseView(library.FranchiseRow{ID: id, Name: name, Kind: library.CustomKind, CategoryID: categoryID, MediaType: category.MediaType}, nil, a.Clock.Now()), nil
}

func editable(err error) error {
	if errors.Is(err, library.ErrNotCustomCollection) {
		return apiserver.ErrFranchiseNotEditable
	}
	return err
}

// inLibrary answers ErrNoFranchise for a collection the library does not list, the same set Get reads.
func (a LibraryFranchises) inLibrary(ctx context.Context, categoryID, franchiseID int64) error {
	category, err := a.category(categoryID)
	if err != nil {
		return err
	}
	if _, listed, err := a.Store.One(ctx, category.MediaType, categoryID, franchiseID); err != nil {
		return err
	} else if !listed {
		return apiserver.ErrNoFranchise
	}
	return nil
}

// Rename implements apiserver.Franchises.
func (a LibraryFranchises) Rename(ctx context.Context, categoryID, franchiseID int64, name string) error {
	if err := a.inLibrary(ctx, categoryID, franchiseID); err != nil {
		return err
	}
	return editable(a.Store.Rename(ctx, franchiseID, name))
}

// Delete implements apiserver.Franchises: a collection made by hand is deleted; a provider's or Solarr's is deleted too,
// and its works are remembered not to belong together, so no pass makes it again.
func (a LibraryFranchises) Delete(ctx context.Context, categoryID, franchiseID int64) error {
	if err := a.inLibrary(ctx, categoryID, franchiseID); err != nil {
		return err
	}
	err := a.Store.Delete(ctx, franchiseID)
	if errors.Is(err, library.ErrNotCustomCollection) {
		return a.Store.DeleteFranchise(ctx, franchiseID)
	}
	return err
}

// AddMember implements apiserver.Franchises.
func (a LibraryFranchises) AddMember(ctx context.Context, categoryID, franchiseID, workID int64) error {
	if err := a.inLibrary(ctx, categoryID, franchiseID); err != nil {
		return err
	}
	if err := editable(a.Store.AddMember(ctx, franchiseID, workID)); err != nil {
		return err
	}
	row, err := a.Store.Get(ctx, franchiseID)
	if err != nil {
		return fmt.Errorf("the work was added, but whether the collection is monitored could not be read: %w", err)
	}
	if row.Monitored && a.MonitorWork != nil {
		return a.MonitorWork(ctx, workID)
	}
	return nil
}

// RemoveMember implements apiserver.Franchises: out of a collection made by hand, or out of a provider's or Solarr's with
// a note that it does not belong with the rest.
func (a LibraryFranchises) RemoveMember(ctx context.Context, categoryID, franchiseID, workID int64) error {
	if err := a.inLibrary(ctx, categoryID, franchiseID); err != nil {
		return err
	}
	err := a.Store.RemoveMember(ctx, franchiseID, workID)
	if errors.Is(err, library.ErrNotCustomCollection) {
		return a.Store.Dismiss(ctx, franchiseID, workID)
	}
	return err
}

// Monitor implements apiserver.Franchises.
func (a LibraryFranchises) Monitor(ctx context.Context, categoryID, franchiseID int64, monitored bool) (int, error) {
	category, err := a.category(categoryID)
	if err != nil {
		return 0, err
	}
	if err := a.inLibrary(ctx, categoryID, franchiseID); err != nil {
		return 0, err
	}
	if row, err := a.Store.Get(ctx, franchiseID); err != nil {
		return 0, err
	} else if row.Kind == library.CustomKind {
		return a.monitorCustom(ctx, franchiseID, monitored)
	}
	provider, ok := a.capability(category)
	if !ok {
		return 0, apiserver.ErrNoFranchise
	}
	added, err := provider.MonitorFranchise(ctx, categoryID, franchiseID, monitored)
	if errors.Is(err, media.ErrNoFranchise) {
		return 0, apiserver.ErrNoFranchise
	}
	return added, err
}

// monitorCustom monitors every work of a hand-made collection, any media type, and answers how many; works put in it
// while it is monitored are monitored too. Unmonitoring leaves the works as they are, as a provider's collection does.
func (a LibraryFranchises) monitorCustom(ctx context.Context, franchiseID int64, monitored bool) (int, error) {
	if a.MonitorWork == nil {
		return 0, apiserver.ErrNoFranchise
	}
	if err := a.Store.SetMonitored(ctx, franchiseID, monitored, 0); err != nil || !monitored {
		return 0, err
	}
	members, err := a.Store.MembersOf(ctx, franchiseID)
	if err != nil {
		return 0, err
	}
	for index, workID := range members {
		if err := a.MonitorWork(ctx, workID); err != nil {
			return index, err
		}
	}
	return len(members), nil
}

// memberStatus is the colour of a work's coverage bar: whole when the wanted item is, unreleased when it is not out yet.
func memberStatus(member library.FranchiseMember, now time.Time) gen.FranchiseMemberStatus {
	whole := member.WantedState == "COMPLETE" || member.WantedState == "UPGRADABLE" || (member.WantedState == "" && member.Files > 0)
	switch {
	case whole:
		return gen.FranchiseMemberStatusComplete
	case member.Elsewhere:
		return gen.FranchiseMemberStatusElsewhere
	case member.AvailableFrom > 0 && time.Unix(member.AvailableFrom, 0).After(now):
		return gen.FranchiseMemberStatusUnreleased
	}
	return gen.FranchiseMemberStatusIncomplete
}

// franchiseView maps a collection with the works the library holds, and those it lacks when the provider lists them.
func franchiseView(row library.FranchiseRow, missing []media.FranchiseMember, now time.Time) gen.Franchise {
	kind := gen.FranchiseKind(row.Kind)
	if kind != gen.FranchiseKindCustom {
		kind = gen.FranchiseKindFranchise
	}
	view := gen.Franchise{CategoryId: row.CategoryID, MediaType: row.MediaType, Id: row.ID, Name: row.Name, Kind: kind, Monitored: row.Monitored, Members: make([]gen.FranchiseMember, 0, len(row.Members)+len(missing))}
	settingsview.SetString(&view.PosterUrl, row.PosterURL)
	settingsview.SetString(&view.Description, row.Description)
	settingsview.SetString(&view.Author, row.Author)
	if len(row.Aliases) > 0 {
		names := row.Aliases
		view.OtherNames = &names
	}
	if len(row.ExternalIDs) > 0 {
		ids := row.ExternalIDs
		view.ExternalIds = &ids
	}
	// A total nobody counted is not claimed: the list then says what is held and no more.
	if row.Total > 0 && row.Counted {
		total := int(row.Total)
		view.Total = &total
	}
	for _, member := range row.Members {
		if member.Year > 0 && int(member.Year) > derefOr(view.NewestYear, 0) {
			year := int(member.Year)
			view.NewestYear = &year
		}
	}
	for _, member := range row.Members {
		workID := member.WorkID
		entry := gen.FranchiseMember{WorkId: &workID, Title: member.Title, Monitored: member.Monitored, HasFile: member.Files > 0}
		status := memberStatus(member, now)
		entry.Status = &status
		entry.PresentCount, entry.RequiredCount = &member.PresentCount, &member.RequiredCount
		settingsview.SetString(&entry.PosterUrl, member.PosterURL)
		if member.Year > 0 {
			year := int(member.Year)
			entry.Year = &year
		}
		view.Members = append(view.Members, entry)
	}
	for _, member := range missing {
		entry := gen.FranchiseMember{Title: member.Title}
		if member.Year > 0 {
			year := member.Year
			entry.Year = &year
		}
		settingsview.SetString(&entry.Provider, member.Provider)
		settingsview.SetString(&entry.ExternalId, member.ExternalID)
		settingsview.SetString(&entry.PosterUrl, member.PosterURL)
		view.Members = append(view.Members, entry)
	}
	return view
}

func firstPoster(members []library.FranchiseMember) string {
	for _, member := range members {
		if member.PosterURL != "" {
			return member.PosterURL
		}
	}
	return ""
}

func derefInt64(value *int64) int64 {
	if value == nil {
		return 0
	}
	return *value
}

func derefOr(value *int, fallback int) int {
	if value == nil {
		return fallback
	}
	return *value
}
