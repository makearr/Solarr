package adult

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/makearr/Solarr/internal/metadata/stashbox"
	"github.com/makearr/Solarr/internal/metadata/theporndb"
	"github.com/makearr/Solarr/internal/metadata/whisparr"
)

// Lane is the section of the one adult library a title belongs to.
type Lane string

// The three lanes: scenes a site published, films (a TPDB film or a TMDB adult film), and Japanese video titles.
const (
	LaneScenes Lane = "scenes"
	LaneMovies Lane = "movies"
	LaneJav    Lane = "jav"
)

// Lanes in the order a page shows them.
var Lanes = []Lane{LaneScenes, LaneMovies, LaneJav}

// CatalogEntry is one title of a performer's or studio's catalog, merged from every source that lists it.
type CatalogEntry struct {
	Lane  Lane
	Scene Scene
	// TmdbID is the film's id at TMDB when a source knows it; it is the dedupe key between film sources.
	TmdbID int
}

// CatalogSubject is a performer or a studio by its id at each server (ProviderStashDB, ProviderThePornDB, ProviderFansDB).
type CatalogSubject struct {
	Performer bool
	// Name is the performer's, which finds them at a server that has no id for them yet.
	Name string
	IDs  map[string]string
}

// WalkedCatalog is what one walk of a subject's catalog read; Complete is false when a source failed or the bound was hit.
type WalkedCatalog struct {
	Entries  []CatalogEntry
	Complete bool
}

// Counts is how many entries each lane holds.
func (w WalkedCatalog) Counts() map[Lane]int {
	counts := map[Lane]int{}
	for _, entry := range w.Entries {
		counts[entry.Lane]++
	}
	return counts
}

// maxCatalogPages bounds one source's walk of one subject (about 25,000 titles on the widest source).
const maxCatalogPages = 250

// SubjectCatalog walks a subject's whole catalog at every source and merges it: Solarr lists what any provider lists.
type SubjectCatalog struct {
	Service Service
	// MaxPages bounds one source's walk; 0 takes maxCatalogPages.
	MaxPages int
}

func (c SubjectCatalog) pages() int { return cmp.Or(c.MaxPages, maxCatalogPages) }

// Walk reads the subject's titles from the stash-box servers, Whisparr's metadata server and ThePornDB's lists, then
// unions them. A failing source costs only its own titles and marks the walk incomplete.
func (c SubjectCatalog) Walk(ctx context.Context, subject CatalogSubject) WalkedCatalog {
	key := subject.memoKey()
	if walked, held := memoHeld[WalkedCatalog](c.Service.Memo, memoCatalog, key); held {
		return walked
	}
	walked := c.walk(ctx, subject)
	if walked.Complete && ctx.Err() == nil {
		c.Service.Memo.keepCatalog(key, walked)
	}
	return walked
}

func (s CatalogSubject) memoKey() string {
	return strconv.FormatBool(s.Performer) + "|" + s.IDs[ProviderStashDB] + "|" + s.IDs[ProviderThePornDB] + "|" + s.IDs[ProviderFansDB]
}

func (c SubjectCatalog) walk(ctx context.Context, subject CatalogSubject) WalkedCatalog {
	subject = c.linked(ctx, subject)
	var found []CatalogEntry
	complete := true
	for _, name := range []string{ProviderStashDB, ProviderFansDB} {
		entries, done := c.stashBox(ctx, name, subject)
		found = append(found, entries...)
		complete = complete && done
	}
	v5Entries, v5Scenes, v5Jav := c.whisparr(ctx, subject)
	found = append(found, v5Entries...)
	complete = complete && (v5Scenes && v5Jav || c.restLists(subject))
	rest, restDone := c.rest(ctx, subject, !v5Scenes, !v5Jav)
	found = append(found, rest...)
	entries := UnionEntries(found)
	for i := range entries {
		entries[i].Scene.Tags = withLaneTag(entries[i].Scene.Tags, entries[i].Lane)
	}
	return WalkedCatalog{Entries: entries, Complete: complete && restDone}
}

// linked completes the subject's ids from Whisparr's server, which carries every source's id on each title: a performer
// known at StashDB only is found at ThePornDB by the credits of their first page, and the other way round.
func (c SubjectCatalog) linked(ctx context.Context, subject CatalogSubject) CatalogSubject {
	subject = c.linkedByName(ctx, subject)
	stash, tpdb := subject.IDs[ProviderStashDB], subject.IDs[ProviderThePornDB]
	if c.Service.Whisparr == nil || (stash == "") == (tpdb == "") {
		return subject
	}
	source, id := whisparr.SourceStashDB, stash
	if stash == "" {
		source, id = whisparr.SourceTpdb, tpdb
	}
	kind := whisparr.SubjectSite
	if subject.Performer {
		kind = whisparr.SubjectPerformer
	}
	page, err := c.Service.Whisparr.CatalogPage(ctx, source, kind, id, "")
	if err != nil {
		return subject
	}
	for _, item := range page.Items {
		var ids whisparr.ForeignIDs
		switch {
		case subject.Performer:
			for _, credit := range item.Credits {
				if same(credit.Performer.ForeignIDs, stash, tpdb) {
					ids = credit.Performer.ForeignIDs
				}
			}
		case item.Studio != nil && same(item.Studio.ForeignIDs, stash, tpdb):
			ids = item.Studio.ForeignIDs
		}
		if ids.StashID != "" && ids.TpdbID != "" {
			linked := CatalogSubject{Performer: subject.Performer, IDs: maps.Clone(subject.IDs)}
			linked.IDs[ProviderStashDB], linked.IDs[ProviderThePornDB] = ids.StashID, ids.TpdbID
			return linked
		}
	}
	return subject
}

// linkedByName finds a performer at ThePornDB by name when only another server knows them: the one parent entry of
// exactly that name, with the same birthday where both servers give one.
func (c SubjectCatalog) linkedByName(ctx context.Context, subject CatalogSubject) CatalogSubject {
	movies := c.Service.Movies
	if !subject.Performer || subject.Name == "" || subject.IDs[ProviderThePornDB] != "" || movies == nil || !movies.Configured() {
		return subject
	}
	birthday := ""
	if id, server := subject.IDs[ProviderStashDB], c.Service.Servers[ProviderStashDB]; id != "" && server != nil && server.Configured() {
		if performer, err := server.FindPerformer(ctx, id); err == nil {
			birthday = performer.BirthDate
		}
	}
	hits, err := movies.SearchPerformers(ctx, subject.Name, theporndb.SearchPageSize)
	if err != nil {
		c.Service.warn(ProviderThePornDB, "performer link", err)
		return subject
	}
	var match *theporndb.PerformerHit
	for i, hit := range hits {
		if !hit.IsParent || NameKey(hit.Name) != NameKey(subject.Name) || (birthday != "" && hit.Extras.Birthday != "" && hit.Extras.Birthday != birthday) {
			continue
		}
		if match != nil {
			return subject
		}
		match = &hits[i]
	}
	if match == nil {
		return subject
	}
	linked := CatalogSubject{Performer: true, Name: subject.Name, IDs: maps.Clone(subject.IDs)}
	linked.IDs[ProviderThePornDB] = match.ID
	return linked
}

// same says an item's ids are the subject's, by whichever of the two ids the subject has.
func same(ids whisparr.ForeignIDs, stash, tpdb string) bool {
	return (stash != "" && ids.StashID == stash) || (tpdb != "" && ids.TpdbID == tpdb)
}

func (c SubjectCatalog) stashBox(ctx context.Context, name string, subject CatalogSubject) ([]CatalogEntry, bool) {
	id := subject.IDs[name]
	server, ok := c.Service.Servers[name]
	if id == "" || !ok || server == nil || !server.Configured() {
		return nil, true
	}
	filter := stashbox.SceneFilter{StudioID: id}
	if subject.Performer {
		filter = stashbox.SceneFilter{PerformerID: id}
	}
	var entries []CatalogEntry
	for page := 1; page <= c.pages(); page++ {
		scenes, err := server.ScenesOf(ctx, filter, page, stashbox.CatalogPageSize)
		if err != nil {
			c.Service.warn(name, "catalog", err)
			return entries, false
		}
		for _, scene := range scenes {
			entries = append(entries, CatalogEntry{Lane: LaneScenes, Scene: FromStashBox(name, scene)})
		}
		if len(scenes) < stashbox.CatalogPageSize {
			return entries, true
		}
	}
	return entries, false
}

// whisparr walks the keyless server's scene and JAV lists, keyed by ThePornDB's id when the subject has one, else StashDB's.
func (c SubjectCatalog) whisparr(ctx context.Context, subject CatalogSubject) (entries []CatalogEntry, scenesDone, javDone bool) {
	if c.Service.Whisparr == nil {
		return nil, false, false
	}
	source, id := whisparr.SourceTpdb, subject.IDs[ProviderThePornDB]
	if id == "" {
		source, id = whisparr.SourceStashDB, subject.IDs[ProviderStashDB]
	}
	if id == "" {
		return nil, true, true
	}
	kind := whisparr.SubjectSite
	if subject.Performer {
		kind = whisparr.SubjectPerformer
	}
	read := func(page func(cursor string) (whisparr.ItemPage, error)) bool {
		cursor := ""
		for range c.pages() {
			got, err := page(cursor)
			if err != nil {
				if !errors.Is(err, whisparr.ErrBuilding) && !errors.Is(err, whisparr.ErrNotFound) {
					c.Service.warn(sourceWhisparr, "catalog", err)
				}
				return errors.Is(err, whisparr.ErrNotFound)
			}
			for _, item := range got.Items {
				entries = append(entries, entryOfItem(item))
			}
			if got.NextCursor == "" || len(got.Items) == 0 {
				return true
			}
			cursor = got.NextCursor
		}
		return false
	}
	scenesDone = read(func(cursor string) (whisparr.ItemPage, error) {
		return c.Service.Whisparr.CatalogPage(ctx, source, kind, id, cursor)
	})
	javDone = true
	if source == whisparr.SourceTpdb {
		javDone = read(func(cursor string) (whisparr.ItemPage, error) {
			return c.Service.Whisparr.JavPage(ctx, kind, id, cursor)
		})
	}
	return entries, scenesDone, javDone
}

// restLists says ThePornDB's own lists can be read for the subject, which covers what Whisparr's server did not give.
func (c SubjectCatalog) restLists(subject CatalogSubject) bool {
	return subject.IDs[ProviderThePornDB] != "" && c.Service.Movies != nil && c.Service.Movies.Configured()
}

// rest walks ThePornDB's own lists: its films always (no other source lists them), its scenes and JAV titles when
// Whisparr's server did not give them whole.
func (c SubjectCatalog) rest(ctx context.Context, subject CatalogSubject, scenes, jav bool) ([]CatalogEntry, bool) {
	if !c.restLists(subject) {
		return nil, true
	}
	uuid, movies := subject.IDs[ProviderThePornDB], c.Service.Movies
	var filter theporndb.CatalogFilter
	var number int
	var err error
	if subject.Performer {
		number, err = movies.PerformerNumber(ctx, uuid)
		filter.PerformerID = number
	} else {
		number, err = movies.SiteNumber(ctx, uuid)
		filter.SiteID = number
	}
	if err != nil {
		c.Service.warn(ProviderThePornDB, "catalog number", err)
		return nil, false
	}
	kinds := []theporndb.Kind{theporndb.KindMovies}
	if jav {
		kinds = append(kinds, theporndb.KindJav)
	}
	if scenes {
		kinds = append(kinds, theporndb.KindScenes)
	}
	var entries []CatalogEntry
	complete := true
	for _, kind := range kinds {
		for page := 1; ; page++ {
			got, err := movies.Catalog(ctx, kind, filter, page)
			if err != nil {
				c.Service.warn(ProviderThePornDB, "catalog "+string(kind), err)
				complete = false
				break
			}
			for _, film := range got.Items {
				entries = append(entries, CatalogEntry{Lane: laneOfKind(kind, film.Type), Scene: FromMovie(film)})
			}
			if page >= got.LastPage || len(got.Items) == 0 {
				break
			}
			if page >= c.pages() {
				complete = false
				break
			}
		}
	}
	return entries, complete
}

// Tags that route a film or a JAV title to its own library through the library kinds' genre rules.
const (
	TagMovie = "Feature Film"
	TagJav   = "JAV"
)

func withLaneTag(tags []string, lane Lane) []string {
	tag := map[Lane]string{LaneMovies: TagMovie, LaneJav: TagJav}[lane]
	if tag == "" || slices.Contains(tags, tag) {
		return tags
	}
	return append(slices.Clone(tags), tag)
}

func laneOfKind(kind theporndb.Kind, itemType string) Lane {
	switch {
	case kind == theporndb.KindJav, strings.EqualFold(itemType, "jav"):
		return LaneJav
	case kind == theporndb.KindMovies, strings.EqualFold(itemType, "movie"):
		return LaneMovies
	}
	return LaneScenes
}

// placeholderDay is the date Whisparr's server gives a title no source dated.
const placeholderDay = "1970-01-01"

// entryOfItem turns one title of Whisparr's server into an entry; its ids are ThePornDB's and StashDB's.
func entryOfItem(in whisparr.Item) CatalogEntry {
	date := validDay(in.ReleaseDate)
	if date == placeholderDay {
		date = ""
	}
	scene := Scene{
		IDs: IDs{ThePornDB: in.ForeignIDs.TpdbID, StashDB: in.ForeignIDs.StashID}, Title: strings.TrimSpace(in.Title), Overview: strings.TrimSpace(in.Overview),
		Date: date, Code: in.Code, DurationSec: in.Duration * 60, Tags: slices.Clone(in.Genres), Sources: []string{ProviderThePornDB},
	}
	if scene.IDs.ThePornDB == "" {
		scene.Sources = []string{ProviderStashDB}
	}
	scene.Year = yearOf(date)
	if studio := in.Studio; studio != nil {
		scene.Studio, scene.Network = strings.TrimSpace(studio.Title), strings.TrimSpace(studio.Network)
		if server, id := serverID(studio.ForeignIDs); id != "" {
			scene.StudioID, scene.StudioProvider = id, studioProvider(server)
		}
	}
	for _, image := range in.Images {
		if len(scene.Images) < maxImages {
			scene.Images = append(scene.Images, Image{Kind: "poster", URL: image.URL, Source: sourceWhisparr})
		}
	}
	for index, credit := range in.Credits {
		performer := credit.Performer
		server, id := serverID(performer.ForeignIDs)
		entry := Credit{Provider: performerProvider(server), ExternalID: id, Name: strings.TrimSpace(cmp.Or(performer.Name, credit.PersonName)),
			Gender: strings.ToUpper(performer.Gender), Role: RolePerformer, Order: index}
		if len(performer.Images) > 0 {
			entry.Image = performer.Images[0].URL
		}
		if entry.Name != "" {
			scene.Credits = append(scene.Credits, entry)
		}
	}
	lane := LaneScenes
	switch in.ItemType {
	case whisparr.ItemMovie:
		lane = LaneMovies
	case whisparr.ItemJav:
		lane = LaneJav
	}
	return CatalogEntry{Lane: lane, Scene: scene, TmdbID: in.ForeignIDs.TmdbID}
}

// serverID is the server and id a studio or performer of Whisparr's server is known by, ThePornDB's first.
func serverID(ids whisparr.ForeignIDs) (server, id string) {
	if ids.TpdbID == "" && ids.StashID != "" {
		return ProviderStashDB, ids.StashID
	}
	return ProviderThePornDB, ids.TpdbID
}

// UnionEntries merges the entries that are one title: first by any id two share, then by studio, day and title. The
// first of a group leads and keeps its credits; the others fill what it lacks and add their ids.
func UnionEntries(entries []CatalogEntry) []CatalogEntry {
	var merged []CatalogEntry
	byKey := map[string]int{}
	for _, entry := range entries {
		keys := entryKeys(entry)
		at := -1
		for _, key := range keys {
			if found, ok := byKey[key]; ok {
				at = found
				break
			}
		}
		if at < 0 {
			at = len(merged)
			merged = append(merged, entry)
		} else {
			lead := merged[at]
			lead.Scene = Merge(lead.Scene, entry.Scene)
			lead.TmdbID = cmp.Or(lead.TmdbID, entry.TmdbID)
			merged[at] = lead
		}
		for _, key := range slices.Concat(keys, entryKeys(merged[at])) {
			byKey[key] = at
		}
	}
	return merged
}

func entryKeys(entry CatalogEntry) []string {
	var keys []string
	ids := entry.Scene.IDs
	for provider, id := range map[string]string{ProviderStashDB: ids.StashDB, ProviderThePornDB: ids.ThePornDB, ProviderFansDB: ids.FansDB} {
		if id != "" {
			keys = append(keys, provider+":"+id)
		}
	}
	if entry.TmdbID != 0 {
		keys = append(keys, "tmdb:"+strconv.Itoa(entry.TmdbID))
	}
	if scene := entry.Scene; scene.Date != "" && scene.Title != "" {
		keys = append(keys, "title:"+NameKey(scene.Studio)+"|"+scene.Date+"|"+NameKey(scene.Title))
	}
	slices.Sort(keys)
	return keys
}
