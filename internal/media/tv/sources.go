package tv

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/metadata/anidb"
	"github.com/makearr/Solarr/internal/metadata/anilist"
	"github.com/makearr/Solarr/internal/metadata/fanart"
	"github.com/makearr/Solarr/internal/metadata/kitsu"
	"github.com/makearr/Solarr/internal/metadata/myanimelist"
	"github.com/makearr/Solarr/internal/metadata/omdb"
	"github.com/makearr/Solarr/internal/metadata/skyhook"
	"github.com/makearr/Solarr/internal/metadata/tvmaze"
)

const (
	sourceSkyhook = "skyhook"
	sourceTVmaze  = "tvmaze"
	sourceAniList = "anilist"
	sourceOMDb    = "omdb"
	sourceFanart  = "fanart"
	sourceKitsu   = "kitsu"
	sourceMAL     = "myanimelist"
	sourceAniDB   = "anidb"
)

// FromKitsu is an anime's synopsis, age rating, average rating (Kitsu writes 0 to 100), poster and the MyAnimeList and AniDB ids its mappings name.
func FromKitsu(in kitsu.Anime) Series {
	series := Series{Title: in.Title, Aliases: in.Aliases, Overview: in.Synopsis, ContentRating: in.AgeRating, RuntimeMin: in.EpisodeLength, FirstAired: in.StartDate, Sources: []string{sourceKitsu}}
	if len(in.StartDate) >= 4 {
		series.Year, _ = strconv.Atoi(in.StartDate[:4])
	}
	if score, err := strconv.ParseFloat(in.AverageRating, 64); err == nil && score > 0 && score <= 100 {
		series.Rating, series.RatingVotes = score/10, in.UserCount
	}
	if in.Poster != "" {
		series.Images = []Image{{Kind: "poster", URL: in.Poster, Source: sourceKitsu}}
	}
	if id, err := strconv.ParseInt(in.Mappings["myanimelist/anime"], 10, 64); err == nil {
		series.IDs.MAL = []int64{id}
	}
	if id, err := strconv.ParseInt(in.Mappings["anidb"], 10, 64); err == nil {
		series.IDs.AniDB = []int64{id}
	}
	return series
}

// FromMAL is an anime's mean score, synopsis and poster from MyAnimeList.
func FromMAL(in myanimelist.Anime) Series {
	series := Series{Title: in.Title, Aliases: in.Aliases, Overview: in.Synopsis, FirstAired: in.StartDate, Rating: in.Score, RatingVotes: int(in.Votes), Sources: []string{sourceMAL}}
	if in.Poster != "" {
		series.Images = []Image{{Kind: "poster", URL: in.Poster, Source: sourceMAL}}
	}
	return series
}

// FromAniDB is an anime's rating and description from AniDB.
func FromAniDB(in anidb.Anime) Series {
	return Series{Title: in.Title, Overview: in.Description, FirstAired: in.StartDate, Rating: in.Score, RatingVotes: int(in.Votes), Sources: []string{sourceAniDB}}
}

// FromOMDb is a series' English plot and IMDb rating; "N/A" is what OMDb writes for what it does not know.
func FromOMDb(in omdb.Movie) Series {
	series := Series{IDs: IDs{IMDb: in.IMDbID}, Sources: []string{sourceOMDb}}
	if in.Plot != "N/A" {
		series.Overview = in.Plot
	}
	if score, err := strconv.ParseFloat(in.IMDbRating, 64); err == nil && score > 0 && score <= 10 {
		series.Rating = score
		votes, _ := strconv.Atoi(strings.ReplaceAll(in.IMDbVotes, ",", ""))
		series.RatingVotes = votes
	}
	return series
}

// FromFanart is the best liked picture of each kind fanart.tv has of a series, English or without text first.
func FromFanart(in fanart.Show) Series {
	series := Series{Sources: []string{sourceFanart}}
	for _, kind := range []struct {
		name   string
		images []fanart.Image
	}{
		{"logo", in.Logos}, {"clearart", in.ClearArt}, {"banner", in.Banners}, {"poster", in.Posters}, {"fanart", in.Backgrounds}, {"thumb", in.Thumbs},
	} {
		if best, ok := fanart.Best(kind.images); ok {
			series.Images = append(series.Images, Image{Kind: kind.name, URL: best.URL, Source: sourceFanart})
		}
	}
	return series
}

// FromSkyhook reads Sonarr's TheTVDB proxy answer into the module's own types.
func FromSkyhook(in skyhook.Series) Series {
	series := Series{
		IDs: IDs{
			TVDB: in.TVDBID, TVmaze: in.TVMazeID, TMDB: in.TMDBID, IMDb: in.IMDbID, TVRage: in.TVRageID,
			AniDB: in.AniDBIDs, MAL: in.MALIDs, AniList: in.AniListIDs,
		},
		Title: in.Title, Overview: in.Overview, FirstAired: in.FirstAired, LastAired: in.LastAired,
		Year: yearOf(in.FirstAired), Status: statusOf(in.Status), RuntimeMin: in.Runtime,
		Network: in.Network, OriginalNetwork: in.OriginalNetwork, Genres: in.Genres, ContentRating: in.ContentRating,
		OriginalLanguage: in.OriginalLanguage, OriginalCountry: in.OriginalCountry, Sources: []string{sourceSkyhook},
	}
	if score, err := strconv.ParseFloat(in.Rating.Value, 64); err == nil && !math.IsNaN(score) && !math.IsInf(score, 0) {
		series.Rating, series.RatingVotes = score, in.Rating.Count
	}
	if in.TimeOfDay != nil {
		series.AirTime = &AirTime{Hour: in.TimeOfDay.Hours, Minute: in.TimeOfDay.Minutes}
	}
	for _, actor := range in.Actors {
		series.Cast = append(series.Cast, Person{Name: actor.Name, Character: actor.Character, Image: actor.Image})
	}
	for _, image := range in.Images {
		series.Images = append(series.Images, Image{Kind: imageKind(image.CoverType), URL: image.URL, Source: sourceSkyhook})
	}
	for _, season := range in.Seasons {
		entry := Season{Number: season.SeasonNumber}
		for _, image := range season.Images {
			switch imageKind(image.CoverType) {
			case "poster":
				entry.Poster = image.URL
			case "banner":
				entry.Banner = image.URL
			}
		}
		series.Seasons = append(series.Seasons, entry)
	}
	for _, episode := range in.Episodes {
		series.Episodes = append(series.Episodes, skyhookEpisode(episode))
	}
	return series
}

func skyhookEpisode(in skyhook.Episode) Episode {
	episode := Episode{
		Season: in.SeasonNumber, Number: in.EpisodeNumber, Title: in.Title, Overview: in.Overview,
		AirDate: in.AirDate, RuntimeMin: in.Runtime, Image: in.Image, Special: in.SeasonNumber == 0,
		IDs: map[string]int64{ProviderTVDB: in.TVDBID}, AirConfidence: ConfidenceUnknown,
	}
	if in.AbsoluteEpisodeNumber != nil {
		episode.Absolute = *in.AbsoluteEpisodeNumber
	}
	if in.AiredBeforeSeasonNumber != nil {
		episode.AiredBeforeSeason = *in.AiredBeforeSeasonNumber
	}
	if in.AiredBeforeEpisodeNumber != nil {
		episode.AiredBeforeEpisode = *in.AiredBeforeEpisodeNumber
	}
	switch stamp, err := time.Parse(time.RFC3339, in.AirDateUTC); {
	case err == nil:
		episode.AirUTC, episode.AirConfidence, episode.AirBasis = stamp, ConfidenceMedium, "tvdb air time"
	case in.AirDate != "":
		episode.AirConfidence, episode.AirBasis = ConfidenceLow, "tvdb air date"
	}
	return episode
}

// FromTVmaze reads TVmaze's answers for one show into the module's own types.
func FromTVmaze(show tvmaze.Show, episodes []tvmaze.Episode, aliases []string, cast []tvmaze.CastMember) Series {
	series := Series{
		IDs:   IDs{TVmaze: show.ID, IMDb: show.Externals.IMDb},
		Title: show.Name, Aliases: aliases, Overview: stripTags(show.Summary), FirstAired: show.Premiered, LastAired: show.Ended,
		Year: yearOf(show.Premiered), Status: statusOfTVmaze(show.Status), RuntimeMin: firstPositive(show.AverageRuntime, show.Runtime),
		Genres: show.Genres, OriginalLanguage: show.Language, Rating: show.Rating.Average, Sources: []string{sourceTVmaze},
	}
	if show.Externals.TheTVDB != nil {
		series.IDs.TVDB = *show.Externals.TheTVDB
	}
	if show.Externals.TVRage != nil {
		series.IDs.TVRage = *show.Externals.TVRage
	}
	channel := show.Network
	if channel == nil {
		channel = show.WebChannel
	}
	timezone := ""
	if channel != nil {
		series.Network = channel.Name
		if channel.Country != nil {
			series.OriginalCountry, timezone = channel.Country.Code, channel.Country.Timezone
		}
	}
	if hour, minute, ok := clockOf(show.Schedule.Time); ok {
		series.AirTime = &AirTime{Hour: hour, Minute: minute, Timezone: timezone}
	}
	if show.Image != nil {
		series.Images = append(series.Images, Image{Kind: "poster", URL: show.Image.Original, Source: sourceTVmaze})
	}
	for _, member := range cast {
		person := Person{Name: member.Person.Name, Character: member.Character.Name}
		if member.Person.Image != nil {
			person.Image = member.Person.Image.Original
		}
		series.Cast = append(series.Cast, person)
	}
	for _, episode := range episodes {
		if episode.Number == nil {
			continue
		}
		series.Episodes = append(series.Episodes, tvmazeEpisode(episode, timezone))
	}
	return series
}

func tvmazeEpisode(in tvmaze.Episode, timezone string) Episode {
	episode := Episode{
		Season: in.Season, Number: *in.Number, Title: in.Name, Overview: stripTags(in.Summary), AirDate: in.Airdate,
		RuntimeMin: in.Runtime, Special: in.Season == 0 || in.Type != "regular", IDs: map[string]int64{ProviderTVmaze: in.ID},
		AirConfidence: ConfidenceUnknown,
	}
	if in.Image != nil {
		episode.Image = in.Image.Original
	}
	if stamp, err := time.Parse(time.RFC3339, in.Airstamp); err == nil && in.Airtime != "" {
		episode.AirUTC, episode.AirConfidence = stamp, ConfidenceHigh
		episode.AirBasis = "tvmaze airstamp"
		if timezone != "" {
			episode.AirBasis += " tz=" + timezone
		}
	} else if in.Airdate != "" {
		episode.AirConfidence, episode.AirBasis = ConfidenceLow, "tvmaze air date"
	}
	return episode
}

// FromAniList reads the entries AniList lists for one anime series into aliases and a banner: the romaji, English and
// native titles and the synonyms are what release groups name anime by.
func FromAniList(entries []anilist.Media) Series {
	series := Series{Sources: []string{sourceAniList}}
	for _, entry := range entries {
		series.Entries = append(series.Entries, AnimeEntry{AniList: entry.ID, Titles: entry.Titles()})
		for _, title := range entry.Titles() {
			series.Aliases = appendDistinct(series.Aliases, title)
		}
		if entry.BannerImage != "" && !hasImage(series.Images, entry.BannerImage) {
			series.Images = append(series.Images, Image{Kind: "banner", URL: entry.BannerImage, Source: sourceAniList})
		}
	}
	return series
}

func hasImage(images []Image, url string) bool {
	for _, image := range images {
		if image.URL == url {
			return true
		}
	}
	return false
}

// Merge combines what several sources know about one series, the first source winning field by field (ADR-8): a later
// source fills what the earlier left empty, adds aliases, and supplies a more trustworthy air time.
func Merge(sources ...Series) Series {
	var merged Series
	var ratings []ProviderRating
	for index, source := range sources {
		if source.Rating > 0 && len(source.Sources) > 0 && !slices.ContainsFunc(ratings, func(one ProviderRating) bool { return one.Provider == source.Sources[0] }) {
			ratings = append(ratings, ProviderRating{Provider: source.Sources[0], Score: source.Rating, Votes: source.RatingVotes})
		}
		if index == 0 {
			merged = source
			merged.Sources = append([]string(nil), source.Sources...)
			continue
		}
		mergeInto(&merged, source)
	}
	merged.Ratings = ratings
	if len(sources) > 1 {
		for _, source := range sources {
			notePlaces(&merged, source)
		}
	}
	return merged
}

func mergeInto(into *Series, other Series) {
	into.Sources = append(into.Sources, other.Sources...)
	fillString(&into.Title, other.Title)
	fillString(&into.Overview, other.Overview)
	fillString(&into.FirstAired, other.FirstAired)
	fillString(&into.LastAired, other.LastAired)
	fillString(&into.Network, other.Network)
	fillString(&into.OriginalNetwork, other.OriginalNetwork)
	fillString(&into.ContentRating, other.ContentRating)
	fillString(&into.OriginalLanguage, other.OriginalLanguage)
	fillString(&into.OriginalCountry, other.OriginalCountry)
	if into.Year == 0 {
		into.Year = other.Year
	}
	if into.Status == "" {
		into.Status = other.Status
	}
	if into.RuntimeMin == 0 {
		into.RuntimeMin = other.RuntimeMin
	}
	if into.Rating == 0 {
		into.Rating, into.RatingVotes = other.Rating, other.RatingVotes
	}
	if len(into.Genres) == 0 {
		into.Genres = other.Genres
	}
	if len(into.Cast) == 0 {
		into.Cast = other.Cast
	}
	if len(into.Credits) == 0 {
		into.Credits = other.Credits
	}
	if len(into.Networks) == 0 {
		into.Networks = other.Networks
	}
	if len(into.Keywords) == 0 {
		into.Keywords = other.Keywords
	}
	if len(into.Seasons) == 0 {
		into.Seasons = other.Seasons
	}
	into.Entries = append(into.Entries, other.Entries...)
	if len(into.DiscGroups) == 0 {
		into.DiscGroups = other.DiscGroups
	}
	into.Images = append(into.Images, other.Images...)
	into.Aliases = appendDistinct(into.Aliases, other.Aliases...)
	mergeIDs(&into.IDs, other.IDs)
	mergeAirTime(into, other)
	mergeEpisodes(into, other)
	for key, rating := range other.EpisodeRatings {
		if _, held := into.EpisodeRatings[key]; held {
			continue
		}
		if into.EpisodeRatings == nil {
			into.EpisodeRatings = map[Key]EpisodeRating{}
		}
		into.EpisodeRatings[key] = rating
	}
}

// ApplyPriority lets the first source in the configured order that holds a field supply it: prose, genres, certification
// and artwork. Identity and numbering stay with the basis, so a library named after TheTVDB keeps its names; a source
// left out of the order supplies none of these.
func ApplyPriority(into *Series, bySource map[string]Series, order []string) {
	var images []Image
	overview, rating := false, false
	genres := false
	for _, name := range order {
		source, found := bySource[name]
		if !found {
			continue
		}
		if !overview && strings.TrimSpace(source.Overview) != "" {
			into.Overview, overview = source.Overview, true
		}
		if !genres && len(source.Genres) > 0 {
			into.Genres, genres = source.Genres, true
		}
		if !rating && source.ContentRating != "" {
			into.ContentRating, rating = source.ContentRating, true
		}
		for _, image := range source.Images {
			if !hasImage(images, image.URL) {
				images = append(images, image)
			}
		}
	}
	into.Images = images
}

func mergeAirTime(into *Series, other Series) {
	switch {
	case into.AirTime == nil:
		into.AirTime = other.AirTime
	case into.AirTime.Timezone == "" && other.AirTime != nil && other.AirTime.Timezone != "":
		// A clock time without its zone is the weaker half of the same fact.
		into.AirTime = other.AirTime
	}
}

func mergeEpisodes(into *Series, other Series) {
	if len(into.Episodes) == 0 {
		into.Episodes = other.Episodes
		return
	}
	byKey := make(map[Key]int, len(other.Episodes))
	for index, episode := range other.Episodes {
		byKey[Key{episode.Season, episode.Number}] = index
	}
	joined := make(map[int]bool, len(other.Episodes))
	keyed, disagreeing := map[int]int{}, map[int]int{}
	for index := range into.Episodes {
		have := &into.Episodes[index]
		at, found := byKey[Key{have.Season, have.Number}]
		if !found {
			continue
		}
		keyed[have.Season]++
		if !sameEpisode(*have, other.Episodes[at]) {
			disagreeing[have.Season]++
			// The sources number this one differently: its counterpart is the one aired the same day, if there is one.
			if at = counterpart(*have, other.Episodes); at < 0 {
				continue
			}
		}
		joined[at] = true
		match := other.Episodes[at]
		for provider, id := range match.IDs {
			if have.IDs == nil {
				have.IDs = map[string]int64{}
			}
			have.IDs[provider] = id
		}
		fillString(&have.Title, match.Title)
		// A file may be named by the title the other source gives, so it stays beside the basis's.
		if match.Title != "" && match.Title != have.Title && !slices.Contains(have.AltTitles, AltTitle{Title: match.Title}) {
			have.AltTitles = append(have.AltTitles, AltTitle{Title: match.Title})
		}
		fillString(&have.Overview, match.Overview)
		fillString(&have.Image, match.Image)
		fillString(&have.AirDate, match.AirDate)
		if have.RuntimeMin == 0 {
			have.RuntimeMin = match.RuntimeMin
		}
		if rank(match.AirConfidence) > rank(have.AirConfidence) {
			have.AirUTC, have.AirConfidence, have.AirBasis = match.AirUTC, match.AirConfidence, match.AirBasis
		}
	}
	into.Episodes = append(into.Episodes, announcedAhead(into.Episodes, other.Episodes, joined)...)
	for season, total := range keyed {
		if disagreeing[season]*4 > total && !slices.Contains(into.NumberingDisagrees, season) {
			into.NumberingDisagrees = append(into.NumberingDisagrees, season)
		}
	}
	slices.Sort(into.NumberingDisagrees)
}

// sameEpisode says two sources' entries under one number are one episode: aired within a day of each other, or, with a
// date missing, equally titled by a title that names something.
func sameEpisode(have, match Episode) bool {
	if have.AirDate != "" && match.AirDate != "" {
		return daysApart(have.AirDate, match.AirDate) <= 1
	}
	title := normalised(have.Title)
	return title != "" && title == normalised(match.Title) && !genericTitle(have.Title) && !genericTitle(match.Title)
}

// counterpart is the index of the one episode of others aired the day have did, -1 when there is none or several.
func counterpart(have Episode, others []Episode) int {
	if have.AirDate == "" {
		return -1
	}
	found := -1
	for index, other := range others {
		if other.AirDate != have.AirDate || !sameEpisode(have, other) {
			continue
		}
		if found >= 0 {
			return -1
		}
		found = index
	}
	return found
}

// announcedAhead are the episodes only the other source lists that come after the last one the basis lists in their
// season (or open the season after its last); a hole inside a season is another numbering's, never filled.
// listedElsewhere says an episode of the same day and title is already held, under whatever number.
func listedElsewhere(have []Episode, episode Episode) bool {
	title := normalised(episode.Title)
	return title != "" && !genericTitle(episode.Title) && slices.ContainsFunc(have, func(held Episode) bool {
		return held.AirDate == episode.AirDate && normalised(held.Title) == title
	})
}

func announcedAhead(have, others []Episode, joined map[int]bool) []Episode {
	highest := map[int]int{}
	lastAired := map[int]string{}
	topSeason := 0
	for _, episode := range have {
		highest[episode.Season] = max(highest[episode.Season], episode.Number)
		lastAired[episode.Season] = max(lastAired[episode.Season], episode.AirDate)
		topSeason = max(topSeason, episode.Season)
	}
	var ahead []Episode
	for index, episode := range others {
		if joined[index] || episode.Season == 0 || episode.AirDate == "" || episode.Season > topSeason+1 {
			continue
		}
		// One already listed under another number, a source counting one running season, is not announced again.
		if episode.Number <= highest[episode.Season] || episode.AirDate <= lastAired[episode.Season] || listedElsewhere(have, episode) {
			continue
		}
		ahead = append(ahead, episode)
	}
	return ahead
}

func daysApart(a, b string) int {
	first, errFirst := time.Parse(time.DateOnly, a)
	second, errSecond := time.Parse(time.DateOnly, b)
	if errFirst != nil || errSecond != nil {
		return math.MaxInt
	}
	return int(math.Abs(first.Sub(second).Hours() / 24))
}

// genericTitle is a placeholder a source gives an episode it has no name for.
func genericTitle(title string) bool {
	folded := normalised(title)
	if folded == "" || folded == "tba" || folded == "tbd" {
		return true
	}
	number, found := strings.CutPrefix(folded, "episode")
	_, err := strconv.Atoi(number)
	return found && err == nil
}

func rank(confidence Confidence) int {
	switch confidence {
	case ConfidenceHigh:
		return 3
	case ConfidenceMedium:
		return 2
	case ConfidenceLow:
		return 1
	default:
		return 0
	}
}

func mergeIDs(into *IDs, other IDs) {
	if into.TVDB == 0 {
		into.TVDB = other.TVDB
	}
	if into.TVmaze == 0 {
		into.TVmaze = other.TVmaze
	}
	if into.TMDB == 0 {
		into.TMDB = other.TMDB
	}
	if into.TVRage == 0 {
		into.TVRage = other.TVRage
	}
	fillString(&into.IMDb, other.IMDb)
	fillString(&into.Wikidata, other.Wikidata)
	if len(into.AniDB) == 0 {
		into.AniDB = other.AniDB
	}
	if len(into.MAL) == 0 {
		into.MAL = other.MAL
	}
	if len(into.AniList) == 0 {
		into.AniList = other.AniList
	}
}

func fillString(into *string, other string) {
	if strings.TrimSpace(*into) == "" {
		*into = other
	}
}

func appendDistinct(list []string, more ...string) []string {
	for _, candidate := range more {
		found := false
		for _, have := range list {
			if strings.EqualFold(have, candidate) {
				found = true
				break
			}
		}
		if !found && strings.TrimSpace(candidate) != "" {
			list = append(list, candidate)
		}
	}
	return list
}

func yearOf(date string) int {
	if len(date) < 4 {
		return 0
	}
	year, err := strconv.Atoi(date[:4])
	if err != nil {
		return 0
	}
	return year
}

func clockOf(text string) (hour, minute int, ok bool) {
	var h, m int
	if _, err := fmt.Sscanf(text, "%d:%d", &h, &m); err != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, 0, false
	}
	return h, m, true
}

func firstPositive(values ...int) int {
	for _, value := range values {
		if value > 0 {
			return value
		}
	}
	return 0
}

func statusOf(skyhookStatus string) Status {
	switch strings.ToLower(skyhookStatus) {
	case "continuing":
		return StatusContinuing
	case "ended":
		return StatusEnded
	case "upcoming":
		return StatusUpcoming
	}
	return ""
}

func statusOfTVmaze(status string) Status {
	switch strings.ToLower(status) {
	case "running":
		return StatusContinuing
	case "ended":
		return StatusEnded
	case "to be determined":
		return StatusContinuing
	case "in development":
		return StatusUpcoming
	}
	return ""
}

func imageKind(coverType string) string {
	switch strings.ToLower(coverType) {
	case "poster":
		return "poster"
	case "banner":
		return "banner"
	case "fanart":
		return "fanart"
	case "logo", "clearlogo":
		return "logo"
	case "clearart":
		return "clearart"
	}
	return strings.ToLower(coverType)
}

// stripTags turns TVmaze's HTML summaries into plain text.
func stripTags(html string) string {
	var out strings.Builder
	inTag := false
	for _, r := range html {
		switch {
		case r == '<':
			inTag = true
		case r == '>':
			inTag = false
		case !inTag:
			out.WriteRune(r)
		}
	}
	return strings.TrimSpace(out.String())
}
