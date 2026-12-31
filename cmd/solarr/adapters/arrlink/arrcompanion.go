// Package arrlink imports from and keeps in step with *Arr apps and Prowlarr.
package arrlink

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/importing/arrimport"
	"github.com/makearr/Solarr/internal/importing/arrmap"
)

// sendsAdds is whether an add reaches a connection's *Arr: the same rule as sending monitoring back (every connection in
// a companion, those that asked otherwise, none in observe), and never in safe mode.
func sendsAdds(safeMode bool, mode settings.SolarrMode, instance settings.ArrInstance) bool {
	return !safeMode && mode.PushesMonitoring(instance.PushMonitoring)
}

// Added tells the connected *Arr about an item added here, when the connection sends monitoring back (always in a companion).
// Movies go to Radarr, series to Sonarr, albums and artists to Lidarr, books to Readarr or Chaptarr, scenes to Whisparr; the rest is left to the person.
func (a ArrSync) Added(ctx context.Context, added apiserver.AddedWork) error {
	if a.SafeMode || a.Cache.Snapshot().SolarrMode() == settings.ModeObserve {
		return nil
	}
	if added.Title == "" {
		if identity, err := a.Identity.WorkIdentityOf(ctx, added.WorkID); err == nil {
			added.Title = identity.CanonicalTitle
		}
	}
	if _, isBook := bookFormat(added.Kind); isBook {
		if handled, err := a.companionChaptarrAdd(ctx, added); handled {
			return err
		}
	}
	if target, ok := mediaTarget(added); ok {
		return a.companionMedia(ctx, added, target)
	}
	ids, err := a.Identity.ExternalIDsOf(ctx, added.WorkID)
	if err != nil {
		return err
	}
	app, sourceID, ok := companionTarget(added, ids)
	if !ok {
		return nil
	}
	instance, found, err := a.companionInstance(ctx, app, added.CategoryID)
	if err != nil || !found || !sendsAdds(a.SafeMode, a.Cache.Snapshot().SolarrMode(), instance) {
		return err
	}
	ctx = withArrRoot(ctx, instance, added.CategoryID)
	apiKey, err := a.Cache.DecryptedAPIKey(ctx, instance.ID)
	if err != nil {
		return err
	}
	client := a.Lidarr(instance.BaseURL, apiKey.Reveal())
	var arrID int64
	var kind string
	switch app {
	case settings.ArrAppRadarr:
		arrID, err = a.companionMovie(ctx, client.Radarr(), sourceID, added)
		kind = arrmap.LinkMovie
	default:
		arrID, err = a.companionSeries(ctx, client.Sonarr(), sourceID, added)
		kind = arrmap.LinkSeries
	}
	if err != nil {
		return fmt.Errorf("%s: %w", instance.Name, err)
	}
	return a.Links.Link(ctx, instance.ID, library.ArrLink{
		SourceKind: kind, SourceID: strconv.FormatInt(arrID, 10), LocalKind: "work", LocalID: added.WorkID,
	})
}

// companionTarget is the *Arr app an added item belongs to and its id there. The item is found by the ids the work holds
// as well as the one it was added by: a collection's film is added as "tmdb:movie", a series from a list as "tmdb".
func companionTarget(added apiserver.AddedWork, ids map[string]string) (settings.ArrApp, int64, bool) {
	known := map[string]string{added.Provider: added.ExternalID}
	for provider, id := range ids {
		if _, have := known[provider]; !have {
			known[provider] = id
		}
	}
	numeric := func(providers ...string) int64 {
		for _, provider := range providers {
			if id, err := strconv.ParseInt(known[provider], 10, 64); err == nil && id > 0 {
				return id
			}
		}
		return 0
	}
	switch added.Kind {
	case "movie":
		if id := numeric("tmdb", "tmdb:movie"); id > 0 {
			return settings.ArrAppRadarr, id, true
		}
	case "series":
		if id := numeric("tvdb"); id > 0 {
			return settings.ArrAppSonarr, id, true
		}
	}
	return "", 0, false
}

// companionInstance is the enabled connection of the app for the library, else the only enabled one of the app.
func (a ArrSync) companionInstance(ctx context.Context, app settings.ArrApp, categoryID int64) (settings.ArrInstance, bool, error) {
	instances, err := a.Cache.ArrInstances(ctx)
	if err != nil {
		return settings.ArrInstance{}, false, err
	}
	var ofApp []settings.ArrInstance
	for _, instance := range instances {
		if instance.Enabled && instance.App == app {
			ofApp = append(ofApp, instance)
		}
	}
	for _, instance := range ofApp {
		if instance.TakesLibrary(categoryID) {
			return instance, true, nil
		}
	}
	if len(ofApp) == 1 {
		return ofApp[0], true, nil
	}
	return settings.ArrInstance{}, false, nil
}

// companionMovie monitors a movie at Radarr and has it search, adding it first when Radarr lacks it; it answers Radarr's id.
func (a ArrSync) companionMovie(ctx context.Context, radarr arrimport.RadarrClient, tmdbID int64, added apiserver.AddedWork) (int64, error) {
	movies, err := radarr.Movies(ctx)
	if err != nil {
		return 0, err
	}
	for _, movie := range movies {
		if movie.TMDBID != tmdbID {
			continue
		}
		// An item added here as not monitored leaves the *Arr's own as it is.
		if !added.Monitored {
			return movie.ID, nil
		}
		if !movie.Monitored {
			if err := radarr.SetMonitored(ctx, "/api/v3/movie", movie.ID, true); err != nil {
				return 0, err
			}
		}
		if !added.Search {
			return movie.ID, nil
		}
		return movie.ID, radarr.SearchMovie(ctx, movie.ID)
	}
	profile, root, err := a.radarrDefaults(ctx, radarr, movies)
	if err != nil {
		return 0, err
	}
	return radarr.AddMovie(ctx, arrimport.RadarrAdd{
		Title: added.Title, TMDBID: tmdbID, QualityProfileID: profile, RootFolderPath: root, Monitored: added.Monitored, Search: added.Monitored && added.Search,
	})
}

// radarrDefaults are the quality profile and root folder most of Radarr's movies use, else its first of each.
func (a ArrSync) radarrDefaults(ctx context.Context, radarr arrimport.RadarrClient, movies []arrimport.RadarrMovie) (int64, string, error) {
	profiles, roots := map[int64]int{}, map[string]int{}
	for _, movie := range movies {
		profiles[movie.QualityProfileID]++
		roots[movie.RootFolderPath]++
	}
	profile, root := mostUsed(profiles), mostUsed(roots)
	if profile == 0 {
		known, err := radarr.QualityProfiles(ctx)
		if err != nil || len(known) == 0 {
			return 0, "", errors.Join(err, errors.New("the Radarr has no quality profile to add with"))
		}
		profile = known[0].ID
	}
	if root == "" {
		folders, err := radarr.RootFolders(ctx)
		if err != nil || len(folders) == 0 {
			return 0, "", errors.Join(err, errors.New("the Radarr has no root folder to add into"))
		}
		root = folders[0].Path
	}
	return profile, preferredRoot(ctx, root), nil
}

// companionSeries is companionMovie for Sonarr.
func (a ArrSync) companionSeries(ctx context.Context, sonarr arrimport.SonarrClient, tvdbID int64, added apiserver.AddedWork) (int64, error) {
	series, err := sonarr.Series(ctx)
	if err != nil {
		return 0, err
	}
	for _, one := range series {
		if one.TVDBID != tvdbID {
			continue
		}
		if !added.Monitored {
			return one.ID, nil
		}
		if !one.Monitored {
			if err := sonarr.SetMonitored(ctx, "/api/v3/series", one.ID, true); err != nil {
				return 0, err
			}
		}
		if !added.Search {
			return one.ID, nil
		}
		return one.ID, sonarr.SearchSeries(ctx, one.ID)
	}
	profiles, languages, roots := map[int64]int{}, map[int64]int{}, map[string]int{}
	for _, one := range series {
		profiles[one.QualityProfileID]++
		languages[one.LanguageProfileID]++
		roots[one.RootFolderPath]++
	}
	profile, root := mostUsed(profiles), mostUsed(roots)
	if profile == 0 {
		known, err := sonarr.QualityProfiles(ctx)
		if err != nil || len(known) == 0 {
			return 0, errors.Join(err, errors.New("the Sonarr has no quality profile to add with"))
		}
		profile = known[0].ID
	}
	if root == "" {
		folders, err := sonarr.RootFolders(ctx)
		if err != nil || len(folders) == 0 {
			return 0, errors.Join(err, errors.New("the Sonarr has no root folder to add into"))
		}
		root = folders[0].Path
	}
	root = preferredRoot(ctx, root)
	monitor, warning := sonarrMonitor(added.MonitorOption)
	id, err := sonarr.AddSeries(ctx, arrimport.SonarrAdd{
		Title: added.Title, TVDBID: tvdbID, QualityProfileID: profile, LanguageProfileID: mostUsed(languages), RootFolderPath: root,
		Monitored: added.Monitored, Monitor: monitor, Search: added.Monitored && added.Search,
	})
	if err == nil && warning != "" {
		err = errors.New(warning)
	}
	return id, err
}

// sonarrMonitor is Sonarr's addOptions.monitor word for a monitor option of Solarr's add dialog. An option Sonarr has no
// counterpart for becomes "none", and the warning says so; the series is still added, as the person did not ask for more.
func sonarrMonitor(option string) (word, warning string) {
	switch option {
	case "", "future":
		return "future", ""
	case "all":
		return "all", ""
	case "missing":
		return "missing", ""
	case "existing":
		return "existing", ""
	case "first_season":
		return "firstSeason", ""
	case "last_season":
		return "lastSeason", ""
	case "pilot":
		return "pilot", ""
	case "none":
		return "none", ""
	}
	return "none", fmt.Sprintf("Sonarr has no %q monitor option: the series was added with none monitored", option)
}

// mostUsed is the key counted most; the zero value of the key when nothing was counted, ties to the smaller key.
func mostUsed[K int64 | string](counts map[K]int) K {
	var best K
	most := 0
	for key, count := range counts {
		if key == *new(K) {
			continue
		}
		if count > most || (count == most && key < best) {
			best, most = key, count
		}
	}
	return best
}

// mediaRef is an added album, artist or scene by the id its provider gives, and the *Arr it goes to.
type mediaRef struct {
	app      settings.ArrApp
	ref      string
	linkKind string
}

// bookFormat is the format an added kind is of a book, in Chaptarr's words; false for what is no book.
func bookFormat(kind string) (string, bool) {
	switch kind {
	case "book":
		return chaptarrEbook, true
	case "audiobook":
		return kind, true
	}
	return "", false
}

// mediaTarget is the *Arr an added album or artist (Lidarr, by MusicBrainz id) or scene (Whisparr, by title) goes to.
func mediaTarget(added apiserver.AddedWork) (mediaRef, bool) {
	_, isBook := bookFormat(added.Kind)
	switch {
	case added.Kind == "album" && added.Provider == "musicbrainz:release-group":
		return mediaRef{settings.ArrAppLidarr, added.ExternalID, arrmap.LinkAlbum}, true
	case added.Kind == "artist" && added.Provider == "musicbrainz:artist":
		return mediaRef{settings.ArrAppLidarr, added.ExternalID, arrmap.LinkArtist}, true
	case isBook && added.Provider == "goodreads":
		return mediaRef{settings.ArrAppReadarr, added.ExternalID, arrmap.LinkBook}, true
	case added.Kind == "adult" || added.Kind == "scene":
		return mediaRef{settings.ArrAppWhisparr, added.ExternalID, arrmap.LinkScene}, true
	}
	return mediaRef{}, false
}

// companionMedia hands an added album, artist or scene to Lidarr or Whisparr, which monitor and search for it.
func (a ArrSync) companionMedia(ctx context.Context, added apiserver.AddedWork, target mediaRef) error {
	instance, found, err := a.companionInstance(ctx, target.app, added.CategoryID)
	if err != nil || !found || !sendsAdds(a.SafeMode, a.Cache.Snapshot().SolarrMode(), instance) {
		return err
	}
	ctx = withArrRoot(ctx, instance, added.CategoryID)
	apiKey, err := a.Cache.DecryptedAPIKey(ctx, instance.ID)
	if err != nil {
		return err
	}
	client := a.Lidarr(instance.BaseURL, apiKey.Reveal())
	var arrID int64
	switch target.app {
	case settings.ArrAppLidarr:
		arrID, err = a.companionMusic(ctx, client, target, added)
	case settings.ArrAppReadarr:
		arrID, err = a.companionBook(ctx, client, target.ref, added)
	default:
		arrID, err = a.companionScene(ctx, client.Whisparr(), target.ref, added)
	}
	if err != nil {
		return fmt.Errorf("%s: %w", instance.Name, err)
	}
	local := library.ArrLink{SourceKind: target.linkKind, SourceID: strconv.FormatInt(arrID, 10), LocalKind: "work", LocalID: added.WorkID}
	return a.Links.Link(ctx, instance.ID, local)
}

// companionBook monitors a book at Readarr and has it search, adding it first when Readarr lacks it. Readarr finds a book
// by its Goodreads work id, the id a book is named by here.
func (a ArrSync) companionBook(ctx context.Context, client arrimport.LidarrClient, ref string, added apiserver.AddedWork) (int64, error) {
	readarr := client.Readarr()
	resource, id, found, err := readarr.LookupBook(ctx, ref)
	if err != nil {
		return 0, err
	}
	if !found {
		return 0, errors.New("the Readarr does not know it")
	}
	if id != 0 {
		if !added.Monitored {
			return id, nil
		}
		if err := readarr.SetMonitored(ctx, "/api/v1/book", id, true); err != nil {
			return 0, err
		}
		if !added.Search {
			return id, nil
		}
		return id, readarr.SearchBook(ctx, id)
	}
	defaults, err := a.readarrDefaults(ctx, readarr)
	if err != nil {
		return 0, err
	}
	defaults.Monitored, defaults.Search = added.Monitored, added.Monitored && added.Search
	return readarr.AddBook(ctx, resource, defaults)
}

// readarrDefaults are the profiles and root folder most of Readarr's authors use, else its first of each.
func (a ArrSync) readarrDefaults(ctx context.Context, readarr arrimport.ReadarrClient) (arrimport.AddDefaults, error) {
	authors, err := readarr.Authors(ctx)
	if err != nil {
		return arrimport.AddDefaults{}, err
	}
	qualities, metadatas, roots := map[int64]int{}, map[int64]int{}, map[string]int{}
	for _, author := range authors {
		qualities[author.QualityProfileID]++
		metadatas[author.MetadataProfileID]++
		roots[author.RootFolderPath]++
	}
	defaults := arrimport.AddDefaults{QualityProfileID: mostUsed(qualities), MetadataProfileID: mostUsed(metadatas), RootFolderPath: mostUsed(roots)}
	if defaults.QualityProfileID == 0 {
		known, err := readarr.QualityProfiles(ctx)
		if err != nil || len(known) == 0 {
			return defaults, errors.Join(err, errors.New("the Readarr has no quality profile to add with"))
		}
		defaults.QualityProfileID = known[0].ID
	}
	if defaults.MetadataProfileID == 0 {
		known, err := readarr.MetadataProfiles(ctx)
		if err != nil || len(known) == 0 {
			return defaults, errors.Join(err, errors.New("the Readarr has no metadata profile to add with"))
		}
		defaults.MetadataProfileID = known[0].ID
	}
	if defaults.RootFolderPath == "" {
		folders, err := readarr.RootFolders(ctx)
		if err != nil || len(folders) == 0 {
			return defaults, errors.Join(err, errors.New("the Readarr has no root folder to add into"))
		}
		defaults.RootFolderPath = folders[0].Path
	}
	defaults.RootFolderPath = preferredRoot(ctx, defaults.RootFolderPath)
	return defaults, nil
}

// companionMusic monitors an artist or album at Lidarr and has it search, adding it first when Lidarr lacks it.
func (a ArrSync) companionMusic(ctx context.Context, lidarr arrimport.LidarrClient, target mediaRef, added apiserver.AddedWork) (int64, error) {
	artist := target.linkKind == arrmap.LinkArtist
	var resource map[string]any
	var id int64
	var found bool
	var err error
	if artist {
		resource, id, found, err = lidarr.LookupArtist(ctx, target.ref)
	} else {
		resource, id, found, err = lidarr.LookupAlbum(ctx, target.ref)
	}
	if err != nil {
		return 0, err
	}
	if !found {
		return 0, errors.New("the Lidarr does not know it")
	}
	path := "/api/v1/album"
	if artist {
		path = "/api/v1/artist"
	}
	if id != 0 {
		if !added.Monitored {
			return id, nil
		}
		if err := lidarr.SetMonitored(ctx, path, id, true); err != nil {
			return 0, err
		}
		if !added.Search {
			return id, nil
		}
		if artist {
			return id, lidarr.SearchArtist(ctx, id)
		}
		return id, lidarr.SearchAlbum(ctx, id)
	}
	defaults, err := a.lidarrDefaults(ctx, lidarr)
	if err != nil {
		return 0, err
	}
	defaults.Monitored, defaults.Monitor, defaults.Search = added.Monitored, lidarrMonitor(added.MonitorOption), added.Monitored && added.Search
	if artist {
		return lidarr.AddArtist(ctx, resource, defaults)
	}
	return lidarr.AddAlbum(ctx, resource, defaults)
}

// lidarrMonitor is Lidarr's addOptions.monitor word: what Solarr's add dialog calls an artist's back catalogue is all of it.
func lidarrMonitor(option string) string {
	switch option {
	case "none", "future", "missing", "existing", "latest", "first":
		return option
	}
	return "all"
}

// lidarrDefaults are the profiles and root folder most of Lidarr's artists use, else its first of each.
func (a ArrSync) lidarrDefaults(ctx context.Context, lidarr arrimport.LidarrClient) (arrimport.AddDefaults, error) {
	artists, err := lidarr.Artists(ctx)
	if err != nil {
		return arrimport.AddDefaults{}, err
	}
	qualities, metadatas, roots := map[int64]int{}, map[int64]int{}, map[string]int{}
	for _, artist := range artists {
		qualities[artist.QualityProfileID]++
		metadatas[artist.MetadataProfileID]++
		roots[artist.RootFolderPath]++
	}
	defaults := arrimport.AddDefaults{QualityProfileID: mostUsed(qualities), MetadataProfileID: mostUsed(metadatas), RootFolderPath: mostUsed(roots)}
	if defaults.QualityProfileID == 0 {
		known, err := lidarr.QualityProfiles(ctx)
		if err != nil || len(known) == 0 {
			return defaults, errors.Join(err, errors.New("the Lidarr has no quality profile to add with"))
		}
		defaults.QualityProfileID = known[0].ID
	}
	if defaults.MetadataProfileID == 0 {
		known, err := lidarr.MetadataProfiles(ctx)
		if err != nil || len(known) == 0 {
			return defaults, errors.Join(err, errors.New("the Lidarr has no metadata profile to add with"))
		}
		defaults.MetadataProfileID = known[0].ID
	}
	if defaults.RootFolderPath == "" {
		folders, err := lidarr.RootFolders(ctx)
		if err != nil || len(folders) == 0 {
			return defaults, errors.Join(err, errors.New("the Lidarr has no root folder to add into"))
		}
		defaults.RootFolderPath = folders[0].Path
	}
	defaults.RootFolderPath = preferredRoot(ctx, defaults.RootFolderPath)
	return defaults, nil
}

// companionScene monitors a scene at Whisparr and has it search, adding it first when Whisparr lacks it. Whisparr
// finds a scene by its title only, so the one whose id is the provider's is picked from what the title finds.
func (a ArrSync) companionScene(ctx context.Context, whisparr arrimport.WhisparrClient, ref string, added apiserver.AddedWork) (int64, error) {
	found, err := whisparr.LookupScenes(ctx, added.Title)
	if err != nil {
		return 0, err
	}
	for _, scene := range found {
		if !sceneHasID(scene, ref) {
			continue
		}
		return a.companionKnownScene(ctx, whisparr, scene, added)
	}
	// A scene from a stash-box Whisparr does not know (FansDB, say) is taken by its exact title when the title names one scene.
	if only, ok := onlyTitled(found, added.Title); ok {
		return a.companionKnownScene(ctx, whisparr, only, added)
	}
	return 0, errors.New("the Whisparr found no scene with that id under that title")
}

// onlyTitled is the one lookup result called exactly title, ignoring case.
func onlyTitled(found []map[string]any, title string) (map[string]any, bool) {
	var match map[string]any
	for _, scene := range found {
		if name, _ := scene["title"].(string); strings.EqualFold(strings.TrimSpace(name), strings.TrimSpace(title)) && title != "" {
			if match != nil {
				return nil, false
			}
			match = scene
		}
	}
	return match, match != nil
}

// sceneHasID says a Whisparr lookup result is the scene with the provider's id, whichever of its id fields carries it.
func sceneHasID(scene map[string]any, ref string) bool {
	for _, field := range []string{"foreignId", "stashId", "tpdbId"} {
		if value, _ := scene[field].(string); value != "" && (value == ref || strings.HasSuffix(value, ":"+ref)) {
			return true
		}
	}
	return false
}

// companionKnownScene monitors a lookup result Whisparr already holds, or adds it first.
func (a ArrSync) companionKnownScene(ctx context.Context, whisparr arrimport.WhisparrClient, scene map[string]any, added apiserver.AddedWork) (int64, error) {
	if id, _ := scene["id"].(float64); id > 0 {
		if !added.Monitored {
			return int64(id), nil
		}
		if err := whisparr.SetMonitored(ctx, arrimport.WhisparrScenePath, int64(id), true); err != nil {
			return 0, err
		}
		if !added.Search {
			return int64(id), nil
		}
		return int64(id), whisparr.SearchScene(ctx, int64(id))
	}
	profiles, err := whisparr.QualityProfiles(ctx)
	if err != nil || len(profiles) == 0 {
		return 0, errors.Join(err, errors.New("the Whisparr has no quality profile to add with"))
	}
	folders, err := whisparr.RootFolders(ctx)
	if err != nil || len(folders) == 0 {
		return 0, errors.Join(err, errors.New("the Whisparr has no root folder to add into"))
	}
	return whisparr.AddScene(ctx, scene, arrimport.AddDefaults{
		QualityProfileID: profiles[0].ID, RootFolderPath: preferredRoot(ctx, folders[0].Path), Monitored: added.Monitored, Search: added.Monitored && added.Search,
	})
}

type arrRootKey struct{}

// withArrRoot carries the *Arr root folder chosen for a library into the add that follows.
func withArrRoot(ctx context.Context, instance settings.ArrInstance, libraryID int64) context.Context {
	if root, chosen := instance.Pull().RootOfLibrary(libraryID); chosen {
		return context.WithValue(ctx, arrRootKey{}, root)
	}
	return ctx
}

// preferredRoot is the root folder chosen for the library when there is one, else the one the add would have used.
func preferredRoot(ctx context.Context, fallback string) string {
	if root, chosen := ctx.Value(arrRootKey{}).(string); chosen && root != "" {
		return root
	}
	return fallback
}
