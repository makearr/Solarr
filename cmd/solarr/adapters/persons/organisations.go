package persons

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/makearr/Solarr/cmd/solarr/adapters/settingsview"
	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/platform/paginate"
)

// Organisations satisfies apiserver.OrganisationsReader over library.Organisations.
type Organisations struct {
	// Now is the clock the "not yet released" status is read at.
	Now           func() int64
	Organisations library.Organisations
	Works         library.Works
	// Imprints lists a publisher's imprints; nil shows none.
	Imprints func(ctx context.Context, publisher string) ([]string, error)
}

// ListOrganisations maps one page of the one organisations list.
func (a Organisations) ListOrganisations(ctx context.Context, query apiserver.PeopleQuery, after paginate.TextCursor, limit int) ([]gen.OrganisationEntry, error) {
	cursor := library.PeopleCursor{ID: after.ID, Set: after.Sort != "" || after.ID != 0}
	if query.Sort == library.PeopleByName || query.Sort == "" {
		cursor.Name = after.Sort
	} else if cursor.Set {
		value, err := strconv.ParseInt(after.Sort, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("%w: invalid organisation cursor: %w", apiserver.ErrInvalidChoice, err)
		}
		cursor.Value = value
	}
	rows, err := a.Organisations.List(ctx, library.OrganisationFilter{
		Visible: query.Visible, Category: query.Category, Roles: query.Roles, Monitored: query.Monitored, FavoriteUserID: query.FavoriteUserID,
		NameContains: query.NameContains, Status: query.Status, Now: settingsview.Instant(a.Now), Sort: query.Sort, Desc: query.Desc,
	}, cursor, limit)
	if err != nil {
		return nil, err
	}
	views := make([]gen.OrganisationEntry, len(rows))
	for i, row := range rows {
		view := gen.OrganisationEntry{
			Id: row.ID, Name: row.Name, SortName: row.SortName, Kind: row.Kind, Monitored: row.Monitored,
			Roles: nonNil(row.Roles), Works: row.Works,
		}
		if row.Latest > 0 {
			latest := int(row.Latest)
			view.Latest = &latest
		}
		settingsview.SetString(&view.Country, row.Country)
		settingsview.SetString(&view.LogoUrl, row.LogoURL)
		views[i] = view
	}
	return views, nil
}

// GetOrganisation maps one organisation in the libraries visible holds; its works come a page at a time from OrganisationCredits.
func (a Organisations) GetOrganisation(ctx context.Context, id int64, visible []int64) (gen.OrganisationDetail, error) {
	profile, err := a.Organisations.Get(ctx, id, visible)
	if errors.Is(err, library.ErrOrganisationNotFound) {
		return gen.OrganisationDetail{}, fmt.Errorf("%w: %w", apiserver.ErrOrganisationNotFound, err)
	}
	if err != nil {
		return gen.OrganisationDetail{}, err
	}
	view := gen.OrganisationDetail{
		Id: profile.ID, Name: profile.Name, SortName: profile.SortName, Kind: profile.Kind, Monitored: profile.Monitored,
		Ids: profile.IDs, Libraries: make([]gen.PersonLibrary, len(profile.Libraries)),
	}
	for i, place := range profile.Libraries {
		view.Libraries[i] = gen.PersonLibrary{CategoryId: place.CategoryID, Role: place.Role, Works: place.Works}
	}
	settingsview.SetString(&view.Country, profile.Country)
	settingsview.SetString(&view.LogoUrl, profile.LogoURL)
	if profile.Kind == "publisher" && a.Imprints != nil {
		imprints, err := a.Imprints(ctx, profile.Name)
		if err != nil {
			return gen.OrganisationDetail{}, err
		}
		if len(imprints) > 0 {
			view.Imprints = &imprints
		}
	}
	return view, nil
}

// OrganisationCredits maps one page of an organisation's works, with their posters read together.
func (a Organisations) OrganisationCredits(ctx context.Context, id int64, visible []int64, cursor string, limit int) ([]apiserver.PersonCreditRow, string, error) {
	after, err := decodeCreditCursor(cursor)
	if err != nil {
		return nil, "", err
	}
	credits, next, err := a.Organisations.CreditsPage(ctx, id, visible, after, limit)
	if err != nil {
		return nil, "", err
	}
	ids := make([]int64, len(credits))
	for i, credit := range credits {
		ids[i] = credit.ID
	}
	posters, err := a.Works.Posters(ctx, ids)
	if err != nil {
		return nil, "", err
	}
	rows := make([]apiserver.PersonCreditRow, len(credits))
	for i, credit := range credits {
		rows[i] = apiserver.PersonCreditRow{CategoryID: credit.CategoryID, Role: credit.Role, Work: personWorkRow(credit.DiscographyRow)}
		rows[i].Work.PosterURL = posters[credit.ID]
	}
	return rows, encodeCreditCursor(next), nil
}
