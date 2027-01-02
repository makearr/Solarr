package media

import "context"

// RowField is one thing an own row can narrow by; a source states the ones it can answer.
type RowField uint32

// The fields; the three sorts are fields too, since not every source can rank by them.
const (
	RowGenre RowField = 1 << iota
	RowYears
	RowLanguage
	RowCountry
	RowRating
	RowVotes
	RowRecent
	RowPerson
	RowStudio
	RowService
	RowSimilar
	RowSortRating
	RowSortNewest
	RowSortRevenue
	RowNetwork
	// RowNewSeason is answered by the library itself: held works with a new or announced season.
	RowNewSeason
)

// RowFieldNames are the fields by the word the API and a stored row use.
var RowFieldNames = []struct {
	Field RowField
	Name  string
}{
	{RowGenre, "genre"}, {RowYears, "years"}, {RowLanguage, "language"}, {RowCountry, "country"}, {RowRating, "rating"}, {RowVotes, "votes"},
	{RowRecent, "recent"}, {RowPerson, "person"}, {RowStudio, "studio"}, {RowService, "service"}, {RowSimilar, "similar"},
	{RowSortRating, "sort_rating"}, {RowSortNewest, "sort_newest"}, {RowSortRevenue, "sort_revenue"}, {RowNetwork, "network"}, {RowNewSeason, "new_season"},
}

// PoolRowFields are the fields what is already recommended can be narrowed by, whatever the media type.
const PoolRowFields = RowGenre | RowYears | RowLanguage | RowRating | RowVotes | RowSortRating | RowSortNewest

// The orders of an own row; empty is by popularity.
const (
	RowByRating  = "rating"
	RowByNewest  = "newest"
	RowByRevenue = "revenue"
)

// RowFilter is what an own row asks for; a zero field does not narrow. It is comparable and stored as JSON.
type RowFilter struct {
	Genre      string  `json:"genre,omitempty"`
	YearFrom   int     `json:"year_from,omitempty"`
	YearTo     int     `json:"year_to,omitempty"`
	Language   string  `json:"language,omitempty"`
	Country    string  `json:"country,omitempty"`
	MinRating  float64 `json:"min_rating,omitempty"`
	MinVotes   int64   `json:"min_votes,omitempty"`
	MaxVotes   int64   `json:"max_votes,omitempty"`
	RecentDays int     `json:"recent_days,omitempty"`
	// The ids are the source's own; a person or publisher of a source without ids is its name.
	Person  string `json:"person,omitempty"`
	Studio  string `json:"studio,omitempty"`
	Service string `json:"service,omitempty"`
	Region  string `json:"region,omitempty"`
	Similar string `json:"similar,omitempty"`
	Sort    string `json:"sort,omitempty"`
	// Network is the source's id of a TV network.
	Network   string `json:"network,omitempty"`
	NewSeason bool   `json:"new_season,omitempty"`
}

// Fields are the fields the filter uses.
func (f RowFilter) Fields() RowField {
	var out RowField
	use := func(used bool, field RowField) {
		if used {
			out |= field
		}
	}
	use(f.Genre != "", RowGenre)
	use(f.YearFrom != 0 || f.YearTo != 0, RowYears)
	use(f.Language != "", RowLanguage)
	use(f.Country != "", RowCountry)
	use(f.MinRating > 0, RowRating)
	use(f.MinVotes > 0 || f.MaxVotes > 0, RowVotes)
	use(f.RecentDays > 0, RowRecent)
	use(f.Person != "", RowPerson)
	use(f.Studio != "", RowStudio)
	use(f.Service != "", RowService)
	use(f.Similar != "", RowSimilar)
	use(f.Sort == RowByRating, RowSortRating)
	use(f.Sort == RowByNewest, RowSortNewest)
	use(f.Sort == RowByRevenue, RowSortRevenue)
	use(f.Network != "", RowNetwork)
	use(f.NewSeason, RowNewSeason)
	return out
}

// Seasonal is a type whose works arrive in seasons, so a row can show those that got a new one.
type Seasonal interface {
	// SeasonOpeners is the LIKE pattern of the ref of a season's first part.
	SeasonOpeners() string
	// OpenedSeason is the number of the season such a ref opens; 0 for specials and any other ref.
	OpenedSeason(ref string) int
}

// RowOption is one choice for a field whose values only a source knows.
type RowOption struct{ ID, Name, Detail string }

// RowOptioning is the capability of a source to name the choices of its person, studio, service or similar field.
type RowOptioning interface {
	RowOptions(ctx context.Context, categoryID int64, field RowField, query, region string) ([]RowOption, error)
}

// RowOptionsOf asks a source for choices; one without the capability, or none at all, has none.
func RowOptionsOf(ctx context.Context, source Recommending, categoryID int64, field RowField, query, region string) ([]RowOption, error) {
	if asked, ok := source.(RowOptioning); ok {
		return asked.RowOptions(ctx, categoryID, field, query, region)
	}
	return nil, nil
}

// RowOptions implements RowOptioning: the first source that has choices answers.
func (j JoinedFeeds) RowOptions(ctx context.Context, categoryID int64, field RowField, query, region string) ([]RowOption, error) {
	for _, source := range j {
		options, err := RowOptionsOf(ctx, source, categoryID, field, query, region)
		if err != nil || len(options) > 0 {
			return options, err
		}
	}
	return nil, nil
}
