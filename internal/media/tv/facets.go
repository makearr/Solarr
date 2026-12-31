package tv

import (
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/media/screen"
)

// facets are a series' own fields beyond the base ones.
var facets = []media.Facet{
	{
		Key: "next_airing", Label: "Next airing", Entity: model.LevelEntityWork, Kind: media.FacetDate,
		Source: media.FacetSource{Kind: media.SourcePartDate, Name: media.PartNext}, Sortable: true, Filterable: true,
	},
	{
		Key: "previous_airing", Label: "Previous airing", Entity: model.LevelEntityWork, Kind: media.FacetDate,
		Source: media.FacetSource{Kind: media.SourcePartDate, Name: media.PartPrevious}, Sortable: true, Filterable: true,
	},
	{
		Key: "rating", Label: "Rating", Entity: model.LevelEntityWork, Kind: media.FacetNumber,
		Source: media.FacetSource{Kind: media.SourceRating}, Sortable: true, Filterable: true,
	},
	{
		Key: "year", Label: "Year", Entity: model.LevelEntityWork, Kind: media.FacetNumber,
		Source: media.FacetSource{Kind: media.SourceColumn, Name: "year"}, Column: true, Sortable: true, Filterable: true,
	},
	{
		Key: "status", Label: "Status", Entity: model.LevelEntityWork, Kind: media.FacetEnum,
		Source:  media.FacetSource{Kind: media.SourceField, Name: "status"},
		Choices: []media.Choice{{Key: string(StatusContinuing), Label: "Continuing"}, {Key: string(StatusEnded), Label: "Ended"}, {Key: string(StatusUpcoming), Label: "Upcoming"}},
		Column:  true, Sortable: true, Filterable: true,
	},
	{
		Key: "series_type", Label: "Series type", Entity: model.LevelEntityWork, Kind: media.FacetEnum,
		Source:  media.FacetSource{Kind: media.SourceField, Name: "series_type"},
		Choices: []media.Choice{{Key: string(SeriesStandard), Label: "Standard"}, {Key: string(SeriesDaily), Label: "Daily"}, {Key: string(SeriesAnime), Label: "Anime"}},
		Column:  true, Filterable: true, Editable: true,
	},
	{
		Key: "season_folder", Label: "Season folders", Entity: model.LevelEntityWork, Kind: media.FacetEnum,
		Source:   media.FacetSource{Kind: media.SourceField, Name: FieldSeasonFolder},
		Choices:  []media.Choice{{Key: SeasonFoldersOn, Label: "Season folders"}, {Key: SeasonFoldersOff, Label: "No season folders"}},
		Editable: true,
	},
	{
		Key: "air_time_zone", Label: "Air time zone", Entity: model.LevelEntityWork, Kind: media.FacetEnum,
		Source:  media.FacetSource{Kind: media.SourceField, Name: FieldAirTimeZone},
		Choices: zoneChoices(), Editable: true, RefreshesWork: true,
	},
	{
		Key: "numbering_disagrees", Label: "Seasons the sources number differently", Entity: model.LevelEntityWork, Kind: media.FacetText,
		Source: media.FacetSource{Kind: media.SourceField, Name: FieldNumberingDisagrees},
	},
	{
		Key: "network", Label: "Network", Entity: model.LevelEntityWork, Kind: media.FacetText,
		Source: media.FacetSource{Kind: media.SourceOrganisation, Name: "network"}, Column: true, Sortable: true, Filterable: true, Badge: true,
	},
	{
		Key: "removed_upstream", Label: "Episodes the provider no longer lists", Entity: model.LevelEntityWork, Kind: media.FacetText,
		Source: media.FacetSource{Kind: media.SourceField, Name: FieldRemovedUpstream},
	},
	{
		Key: "genre", Label: "Genre", Entity: model.LevelEntityWork, Kind: media.FacetList,
		Source: media.FacetSource{Kind: media.SourceGenreTree, Name: screen.GenreTree.Key}, Sortable: true, Filterable: true,
	},
	{
		Key: "original_country", Label: "Original country", Entity: model.LevelEntityWork, Kind: media.FacetText,
		Source: media.FacetSource{Kind: media.SourceField, Name: "original_country"}, Filterable: true,
	},
	{
		Key: "original_language", Label: "Original language", Entity: model.LevelEntityWork, Kind: media.FacetText,
		Source: media.FacetSource{Kind: media.SourceColumn, Name: "original_language"}, Filterable: true,
	},
	{
		Key: "runtime", Label: "Runtime", Entity: model.LevelEntityWork, Kind: media.FacetDuration,
		Source: media.FacetSource{Kind: media.SourceColumn, Name: "runtime_ms"}, Column: true,
	},
}
