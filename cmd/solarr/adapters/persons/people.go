package persons

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/makearr/Solarr/cmd/solarr/adapters/settingsview"
	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/listfilter"
	"github.com/makearr/Solarr/internal/platform/paginate"
)

// People satisfies apiserver.PeopleReader, PeopleSubscriber and SubscriptionPreviewer over library.People; Provider is needed only for Preview (todo 4.4).
type People struct {
	// Now is the clock the "not yet released" status is read at.
	Now func() int64
	// RootPaths answers the root folders' paths by id, for a filter on a file's path; nil matches none.
	RootPaths func() map[int64]string
	People    library.People
	Works     library.Works
	// Profiling answers the media type of a library as a profiling one, when it is.
	Profiling func(categoryID int64) (media.Profiling, bool)
	// OrganisationProfiling is Profiling for a studio's, label's or publisher's page.
	OrganisationProfiling func(categoryID int64) (media.OrganisationProfiling, bool)
	// Roles answers every credit role the media types declare, for a custom filter's role choices.
	Roles         func() []string
	Subscriptions library.Subscriptions
	Provider      musicbrainz.Provider
	Categories    settingsview.Categories
	Clock         clock.Clock
	// Picture answers the address of the picture in use for a person (the chosen one, else the provider's); nil keeps the provider photo.
	Picture func(ctx context.Context, personID int64) string
	// Warm asks for a person's details to be read ahead of the background work; optional.
	Warm func(ctx context.Context, personID int64)
	// Gaps are the ids a reader can add to a person who already has the first; such a person is read although they have details.
	Gaps []library.IdentityGap
}

// Remove stops following an artist then deletes them (revision 7.3); the subscription goes first so a half-finished removal never leaves a subscription to a missing person, and files are never touched.
func (a People) Remove(ctx context.Context, personID, _ int64) error {
	if _, err := a.People.Person(ctx, personID); err != nil {
		return err
	}
	// Every account's follows (user 0): the person goes for everyone, and a follow left behind points at nothing.
	follows, err := a.Subscriptions.FollowsOf(ctx, library.Subject{Type: "person", ID: personID}, 0)
	if err != nil {
		return fmt.Errorf("adapters: follows of person %d: %w", personID, err)
	}
	for _, followed := range follows {
		if err := a.Subscriptions.Delete(ctx, followed.ID); err != nil {
			return fmt.Errorf("adapters: delete follow %d: %w", followed.ID, err)
		}
	}
	return a.People.Delete(ctx, personID)
}

// ListPeople maps one page of the one people list.
func (a People) ListPeople(ctx context.Context, query apiserver.PeopleQuery, after paginate.TextCursor, limit int) ([]gen.PersonEntry, error) {
	where, err := listfilter.Parse(query.Where, library.PersonFields(a.Roles()))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", apiserver.ErrInvalidChoice, err)
	}
	cursor := library.PeopleCursor{ID: after.ID, Set: after.Sort != "" || after.ID != 0}
	if query.Sort == library.PeopleByName || query.Sort == "" {
		cursor.Name = after.Sort
	} else if cursor.Set {
		value, err := strconv.ParseInt(after.Sort, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("%w: invalid people cursor: %w", apiserver.ErrInvalidChoice, err)
		}
		cursor.Value = value
	}
	rows, err := a.People.List(ctx, library.PeopleFilter{
		RootPaths: a.rootPaths(),
		Visible:   query.Visible, Category: query.Category, Roles: query.Roles, Monitored: query.Monitored, FavoriteUserID: query.FavoriteUserID,
		NameContains: query.NameContains, Where: where, Status: query.Status, Now: settingsview.Instant(a.Now), Sort: query.Sort, Desc: query.Desc,
	}, cursor, limit)
	if err != nil {
		return nil, err
	}
	views := make([]gen.PersonEntry, len(rows))
	for i, row := range rows {
		view := gen.PersonEntry{
			Id: row.ID, Name: row.Name, SortName: row.SortName, Monitored: row.Monitored, Roles: row.Roles,
			Works: row.Works, Wanted: row.Wanted, Complete: row.Complete, Downloading: row.Downloading, AddedAt: &row.AddedAt,
		}
		if view.Roles == nil {
			view.Roles = []string{}
		}
		if row.Latest > 0 {
			latest := int(row.Latest)
			view.Latest = &latest
		}
		settingsview.SetString(&view.Disambiguation, row.Disambiguation)
		settingsview.SetString(&view.Kind, row.Kind)
		settingsview.SetString(&view.Country, row.Country)
		settingsview.SetString(&view.Born, row.Born)
		settingsview.SetString(&view.Died, row.Died)
		settingsview.SetString(&view.ImageUrl, row.ImageURL)
		settingsview.SetString(&view.Character, row.Character)
		if row.NoArtwork {
			view.NoArtwork = &row.NoArtwork
		}
		views[i] = view
	}
	return views, nil
}

// GetPersonDetail maps one person in the libraries visible holds; their credits come a page at a time from PersonCredits.
func (a People) GetPersonDetail(ctx context.Context, id int64, visible []int64) (gen.PersonDetail, error) {
	profile, err := a.People.Get(ctx, id, visible)
	if errors.Is(err, library.ErrPersonNotFound) {
		return gen.PersonDetail{}, fmt.Errorf("%w: %w", apiserver.ErrPersonNotFound, err)
	}
	if err != nil {
		return gen.PersonDetail{}, err
	}
	a.warm(ctx, profile)
	view := gen.PersonDetail{
		Id: profile.ID, Name: profile.Name, SortName: profile.SortName, Monitored: profile.Monitored,
		Aliases: nonNil(profile.Aliases), Genres: nonNil(profile.Genres), Ids: profile.IDs,
		Libraries: make([]gen.PersonLibrary, len(profile.Libraries)),
	}
	for i, place := range profile.Libraries {
		view.Libraries[i] = gen.PersonLibrary{CategoryId: place.CategoryID, Role: place.Role, Works: place.Works}
	}
	settingsview.SetString(&view.Disambiguation, profile.Disambiguation)
	settingsview.SetString(&view.Kind, profile.Kind)
	settingsview.SetString(&view.Gender, profile.Gender)
	settingsview.SetString(&view.Country, profile.Country)
	settingsview.SetString(&view.Born, profile.Born)
	settingsview.SetString(&view.Died, profile.Died)
	settingsview.SetString(&view.ImageUrl, profile.ImageURL)
	// One source of truth: the picture a person chose is the one the page and every card show.
	if a.Picture != nil {
		settingsview.SetString(&view.ImageUrl, a.Picture(ctx, profile.ID))
	}
	settingsview.SetString(&view.Biography, profile.Biography)
	if len(profile.GenreTags) > 0 {
		tags := make([]gen.PersonGenreTag, len(profile.GenreTags))
		for i, genre := range profile.GenreTags {
			tags[i] = gen.PersonGenreTag{Id: genre.TagID, Name: genre.Name}
		}
		view.GenreTags = &tags
	}
	view.Attributes = attributesView(profile.Attributes)
	if extras := profile.Extras; len(extras.Facts)+len(extras.Links)+len(extras.Images) > 0 {
		facts := make([]gen.PersonFact, len(extras.Facts))
		for i, fact := range extras.Facts {
			facts[i] = gen.PersonFact{Label: fact.Label, Value: fact.Value}
		}
		links := idLinks(profile.IDs)
		seen := map[string]bool{}
		for _, link := range links {
			seen[link.Url] = true
		}
		for _, link := range extras.Links {
			// The addresses come from community-edited databases and become a link in the page: only a web address
			// may, never a javascript: or data: one.
			if webAddress(link.URL) && !seen[link.URL] {
				links = append(links, gen.PersonWebLink{Label: link.Label, Url: link.URL})
			}
		}
		view.Facts, view.Links, view.Images = &facts, &links, &extras.Images
	} else if links := idLinks(profile.IDs); len(links) > 0 {
		view.Links = &links
	}
	return view, nil
}

// PersonCredits maps one page of a person's credits, with the posters of its works read together.
func (a People) PersonCredits(ctx context.Context, id int64, visible []int64, cursor string, limit int) ([]apiserver.PersonCreditRow, string, error) {
	after, err := decodeCreditCursor(cursor)
	if err != nil {
		return nil, "", err
	}
	credits, next, err := a.People.CreditsPage(ctx, id, visible, after, limit)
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
		rows[i] = apiserver.PersonCreditRow{
			CategoryID: credit.CategoryID, Role: credit.Role, Character: credit.Character, Parts: credit.Parts,
			Work: personWorkRow(credit.DiscographyRow),
		}
		rows[i].Work.PosterURL = posters[credit.ID]
	}
	return rows, encodeCreditCursor(next), nil
}

// encodeCreditCursor makes a credit cursor opaque; "" for none.
func encodeCreditCursor(cursor *library.CreditCursor) string {
	if cursor == nil {
		return ""
	}
	raw, _ := json.Marshal(cursor)
	return base64.RawURLEncoding.EncodeToString(raw)
}

func decodeCreditCursor(token string) (*library.CreditCursor, error) {
	if token == "" {
		return nil, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return nil, fmt.Errorf("%w: not a cursor this server gave", paginate.ErrBadCursor)
	}
	var cursor library.CreditCursor
	if err := json.Unmarshal(raw, &cursor); err != nil {
		return nil, fmt.Errorf("%w: not a cursor this server gave", paginate.ErrBadCursor)
	}
	return &cursor, nil
}

// KnownFor maps what the library's media type knows the person for.
func (a People) KnownFor(ctx context.Context, id, categoryID int64, visible []int64) ([]gen.KnownFor, error) {
	if _, err := a.People.Get(ctx, id, visible); errors.Is(err, library.ErrPersonNotFound) {
		return nil, fmt.Errorf("%w: %w", apiserver.ErrPersonNotFound, err)
	} else if err != nil {
		return nil, err
	}
	profiling, ok := a.Profiling(categoryID)
	if !ok {
		return []gen.KnownFor{}, nil
	}
	titles, err := profiling.KnownFor(ctx, id, categoryID)
	if err != nil {
		return nil, err
	}
	return a.knownForViews(titles, categoryID, visible), nil
}

// OrganisationKnownFor maps what the library's media type knows the studio, label or publisher for.
func (a People) OrganisationKnownFor(ctx context.Context, id, categoryID int64, visible []int64) ([]gen.KnownFor, error) {
	if a.OrganisationProfiling == nil {
		return []gen.KnownFor{}, nil
	}
	profiling, ok := a.OrganisationProfiling(categoryID)
	if !ok {
		return []gen.KnownFor{}, nil
	}
	titles, err := profiling.OrganisationKnownFor(ctx, id, categoryID)
	if err != nil {
		return nil, err
	}
	return a.knownForViews(titles, categoryID, visible), nil
}

func (a People) knownForViews(titles []media.KnownFor, categoryID int64, visible []int64) []gen.KnownFor {
	views := []gen.KnownFor{}
	for _, title := range titles {
		view := gen.KnownFor{Provider: title.Provider, ExternalId: title.ExternalID, Kind: title.Kind, Title: title.Title}
		if title.Year > 0 {
			view.Year = &title.Year
		}
		if title.WorkID > 0 {
			view.WorkId = &title.WorkID
		}
		addType := title.Kind
		if title.AddType != "" {
			addType = string(title.AddType)
		}
		if library := a.LibraryFor(addType, categoryID, visible); library > 0 {
			view.AddLibraryId = &library
		}
		settingsview.SetString(&view.PosterUrl, title.PosterURL)
		settingsview.SetString(&view.Role, title.Role)
		if title.Lane != "" {
			lane := gen.KnownForLane(title.Lane)
			view.Lane = &lane
		}
		views = append(views, view)
	}
	return views
}

// personWorkRow maps a credited work with the facts its status colour is decided from.
func personWorkRow(work library.DiscographyRow) apiserver.PersonWorkRow {
	row := apiserver.PersonWorkRow{
		ID: work.ID, MediaType: work.MediaType, Title: work.CanonicalTitle, SortTitle: work.SortTitle,
		OnDisk: work.OnDiskCount > 0, Elsewhere: work.Elsewhere, Downloading: work.Downloading, Unverified: work.Unverified,
		CatalogueOnly: work.CatalogueOnly, Composer: work.Composer, ComposerSort: work.ComposerSort,
		SecondaryTypes: strings.FieldsFunc(work.SecondaryTypes, func(r rune) bool { return r == ';' }),
	}
	if work.Year.Valid {
		row.Year = &work.Year.Int64
	}
	if work.Subtype.Valid {
		row.PrimaryType = &work.Subtype.String
	}
	if work.WantedState.Valid {
		row.WantedState = &work.WantedState.String
	}
	if work.PresentCount.Valid {
		row.PresentCount = &work.PresentCount.Int64
	}
	if work.RequiredCount.Valid {
		row.RequiredCount = &work.RequiredCount.Int64
	}
	if work.AvailableFrom.Valid {
		at := time.Unix(work.AvailableFrom.Int64, 0).UTC()
		row.AvailableFrom = &at
	}
	return row
}

func nonNil(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}

// LibraryFor is the library a work of the media type is added to from a person's page: the page's own when it is of
// that type, else the first the caller can read that is, 0 when none.
func (a People) LibraryFor(mediaType string, pageCategoryID int64, visible []int64) int64 {
	if a.Categories.Cache == nil {
		return 0
	}
	snapshot := a.Categories.Cache.Snapshot()
	if category, found := snapshot.Category(pageCategoryID); found && category.MediaType == mediaType && slices.Contains(visible, pageCategoryID) {
		return pageCategoryID
	}
	for _, category := range snapshot.Categories() {
		if category.MediaType == mediaType && slices.Contains(visible, category.ID) {
			return category.ID
		}
	}
	return 0
}

// Edit implements apiserver.PersonEditor.
func (a People) Edit(ctx context.Context, personID int64, edit gen.PersonEdit) error {
	given := edit.Attributes
	attributes := library.PersonAttributes{
		Nationality: derefString(given.Nationality), HeightCm: derefInt(given.HeightCm), WeightKg: derefInt(given.WeightKg),
		Measurements: derefString(given.Measurements), HairColor: derefString(given.HairColor), Ethnicity: derefString(given.Ethnicity),
		Tattoos: derefString(given.Tattoos), Piercings: derefString(given.Piercings),
	}
	if given.Status != nil {
		attributes.Status = string(*given.Status)
	}
	err := a.People.Edit(ctx, personID, library.PersonEdit{Name: edit.Name, Gender: derefString(edit.Gender), Attributes: attributes})
	return personError(err)
}

// Merge implements apiserver.PersonEditor.
func (a People) Merge(ctx context.Context, loserID, winnerID int64) error {
	return personError(a.People.MergePeople(ctx, loserID, winnerID))
}

// Merges implements apiserver.PersonEditor.
func (a People) Merges(ctx context.Context, personID int64) ([]gen.PersonMergeEntry, error) {
	merges, err := a.People.PersonMerges(ctx, personID)
	if err != nil {
		return nil, err
	}
	out := make([]gen.PersonMergeEntry, len(merges))
	for i, merge := range merges {
		out[i] = gen.PersonMergeEntry{Id: merge.ID, Name: merge.Name, Reason: gen.PersonMergeEntryReason(merge.Reason), MergedAt: time.Unix(merge.MergedAt, 0)}
	}
	return out, nil
}

// Unmerge implements apiserver.PersonEditor.
func (a People) Unmerge(ctx context.Context, personID, mergeID int64, preview bool) ([]gen.PersonUnmergeLine, error) {
	lines, err := a.People.UnmergePerson(ctx, personID, mergeID, preview)
	if errors.Is(err, library.ErrUnmergeRefused) {
		return nil, fmt.Errorf("%w: %w", apiserver.ErrMergeGone, err)
	}
	if err != nil {
		return nil, err
	}
	out := make([]gen.PersonUnmergeLine, len(lines))
	for i, line := range lines {
		out[i] = gen.PersonUnmergeLine{Table: line.Table, Restored: line.Restored, Skipped: line.Skipped}
	}
	return out, nil
}

// IDs lists a person's provider ids, held and forgotten.
func (a People) IDs(ctx context.Context, personID int64) (gen.PersonIds, error) {
	ids, err := a.People.IDs(ctx, personID)
	if err != nil {
		return gen.PersonIds{}, personError(err)
	}
	out := gen.PersonIds{Held: []gen.PersonProviderId{}, Forgotten: []gen.PersonForgottenId{}, Works: ids.Works, Follows: ids.Follows, Pictures: ids.Pictures}
	for _, id := range ids.Held {
		out.Held = append(out.Held, gen.PersonProviderId{Provider: id.Provider, ExternalId: id.ExternalID})
	}
	for _, id := range ids.Forgotten {
		entry := gen.PersonForgottenId{Provider: id.Provider, ExternalId: id.ExternalID}
		if id.HolderID != 0 {
			entry.HolderId, entry.HolderName = &id.HolderID, &id.HolderName
		}
		out.Forgotten = append(out.Forgotten, entry)
	}
	return out, nil
}

// ForgetID takes a wrong id from a person.
func (a People) ForgetID(ctx context.Context, personID int64, id gen.PersonProviderId) error {
	return personIDError(a.People.ForgetID(ctx, personID, library.PersonID{Provider: id.Provider, ExternalID: id.ExternalId}))
}

// RestoreID takes a forgetting back.
func (a People) RestoreID(ctx context.Context, personID int64, id gen.PersonProviderId) error {
	return personIDError(a.People.RestoreID(ctx, personID, library.PersonID{Provider: id.Provider, ExternalID: id.ExternalId}))
}

func personIDError(err error) error {
	if errors.Is(err, library.ErrNoSuchPersonID) {
		return fmt.Errorf("%w: %w", apiserver.ErrPersonIDGone, err)
	}
	return err
}

func personError(err error) error {
	if errors.Is(err, library.ErrPersonNotFound) {
		return fmt.Errorf("%w: %w", apiserver.ErrPersonNotFound, err)
	}
	return err
}

func derefString(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func derefInt(value *int) int {
	if value == nil {
		return 0
	}
	return *value
}

// attributesView maps a person's attributes; nil when none is known.
func attributesView(in library.PersonAttributes) *gen.PersonAttributes {
	if in == (library.PersonAttributes{}) {
		return nil
	}
	view := gen.PersonAttributes{}
	settingsview.SetString(&view.Nationality, in.Nationality)
	settingsview.SetString(&view.Measurements, in.Measurements)
	settingsview.SetString(&view.HairColor, in.HairColor)
	settingsview.SetString(&view.Ethnicity, in.Ethnicity)
	settingsview.SetString(&view.Tattoos, in.Tattoos)
	settingsview.SetString(&view.Piercings, in.Piercings)
	if in.HeightCm > 0 {
		view.HeightCm = &in.HeightCm
	}
	if in.WeightKg > 0 {
		view.WeightKg = &in.WeightKg
	}
	if in.Status != "" {
		status := gen.PersonAttributesStatus(in.Status)
		view.Status = &status
	}
	return &view
}

// webAddress says whether a provider's address is an absolute http or https one, the only kind the page may link to.
func webAddress(raw string) bool {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Host == "" {
		return false
	}
	scheme := strings.ToLower(parsed.Scheme)
	return scheme == "http" || scheme == "https"
}

// detailsRetry is how long a person whose page is open stays unasked after their details were tried.
const detailsRetry = 24 * time.Hour

// warm asks for the details of a person who has none, or lacks an id a reader can add, once a day at most: an opened page should not wait for the sweeps.
func (a People) warm(ctx context.Context, profile library.PersonProfile) {
	bare := profile.Biography == "" && profile.Born == "" && profile.ImageURL == ""
	if a.Warm == nil || a.Clock == nil || !bare && !a.lacksReadableID(profile) {
		return
	}
	if asked, err := a.People.DetailsAsked(ctx, profile.ID, a.Clock.Now().Add(-detailsRetry)); err != nil || asked {
		return
	}
	a.Warm(ctx, profile.ID)
}

// lacksReadableID says whether the person has an id at a source whose reader can give them one they do not have.
func (a People) lacksReadableID(profile library.PersonProfile) bool {
	for _, gap := range a.Gaps {
		if _, has := profile.IDs[gap.Has]; has {
			if _, lacks := profile.IDs[gap.Lacks]; !lacks {
				return true
			}
		}
	}
	return false
}

func (a People) rootPaths() map[int64]string {
	if a.RootPaths == nil {
		return nil
	}
	return a.RootPaths()
}
