package movie

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/importing/arrimport"
	"github.com/makearr/Solarr/internal/importing/arrmap"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/metadata/tmdb"
)

// PersonListImplementation is Radarr's list of one TMDB person's films, read as a followed person.
const PersonListImplementation = "TMDbPersonImport"

// WatchedList names the import lists read as people.
func (r RadarrImport) WatchedList() string { return PersonListImplementation }

// personListRoles are the switches of a Radarr person list, in the order the roles are offered.
var personListRoles = []struct{ field, role string }{
	{"personCast", RoleActor}, {"personCastDirector", RoleDirector}, {"personCastWriting", RoleWriter},
	{"personCastProducer", RoleProducer}, {"personCastSound", RoleComposer},
}

// WatchedType is the type a person list's follow is for.
func (r RadarrImport) WatchedType() media.Key { return MediaType }

// Watched lists Radarr's person lists, one entry per person; Radarr has no monitored cast of its own.
func (r RadarrImport) Watched(ctx context.Context, client arrimport.LidarrClient) ([]arrmap.Watched, error) {
	lists, err := client.Radarr().ImportLists(ctx)
	if err != nil {
		return nil, err
	}
	var watched []arrmap.Watched
	at := map[string]int{}
	for _, list := range lists {
		id := strings.TrimSpace(list.Fields["personId"])
		if !strings.EqualFold(list.Implementation, PersonListImplementation) || id == "" {
			continue
		}
		index, seen := at[id]
		if !seen {
			index = len(watched)
			at[id] = index
			watched = append(watched, arrmap.Watched{LinkKind: arrmap.LinkPersonList, SourceID: id, Subject: "person",
				Provider: tmdb.KeyPerson, ExternalID: id, Name: list.Name, RootFolder: list.RootFolderPath})
		}
		if !list.Enabled {
			continue
		}
		watched[index].Monitored = true
		for _, one := range personListRoles {
			if strings.EqualFold(list.Fields[one.field], "true") && !slices.Contains(watched[index].Roles, one.role) {
				watched[index].Roles = append(watched[index].Roles, one.role)
			}
		}
	}
	return watched, nil
}

// Resolve finds the person by TMDB id, taking a new one's name from TMDB: a list is called what its owner typed.
func (r RadarrImport) Resolve(ctx context.Context, watched arrmap.Watched, _ int64, create bool) (int64, bool, error) {
	id, held, err := r.Monitors.People.FindByExternalID(ctx, watched.Provider, watched.ExternalID)
	if err != nil || held || !create {
		return id, held, err
	}
	number, err := strconv.ParseInt(watched.ExternalID, 10, 64)
	if err != nil {
		return 0, false, fmt.Errorf("movie: person list %q: id %q: %w", watched.Name, watched.ExternalID, err)
	}
	if r.Persons == nil {
		return 0, false, fmt.Errorf("movie: person list %q: no TMDB source", watched.Name)
	}
	person, err := r.Persons.Person(ctx, number)
	if err != nil {
		return 0, false, fmt.Errorf("movie: person list %q: %w", watched.Name, err)
	}
	id, err = r.Monitors.People.ResolvePerson(ctx, r.Monitors.Clock.Now(), library.PersonLink{
		Provider: watched.Provider, ExternalID: watched.ExternalID, Person: library.PersonIdentity{Name: person.Name}})
	return id, err == nil, err
}
