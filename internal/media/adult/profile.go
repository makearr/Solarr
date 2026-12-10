package adult

import (
	"context"
	"slices"

	"github.com/makearr/Solarr/internal/media"
)

// PerformerScenes is the adult type's part of a performer's page: their titles at every provider that the library lacks.
type PerformerScenes struct {
	Service Service
	People  FollowPeople
	// Held says the library holds a scene by its ids; nil asks the service.
	Held func(ctx context.Context, ids IDs) (int64, bool)
}

// KnownFor implements media.Profiling: every title any provider lists for the performer that the library does not hold,
// newest first, each in its lane.
func (p PerformerScenes) KnownFor(ctx context.Context, personID, _ int64) ([]media.KnownFor, error) {
	name, err := p.People.Name(ctx, personID)
	if err != nil {
		return nil, err
	}
	subject := CatalogSubject{Performer: true, Name: name, IDs: map[string]string{}}
	for _, name := range serverOrder {
		id, found, err := p.People.ExternalIDFor(ctx, personID, performerProvider(name))
		if err != nil {
			return nil, err
		}
		if found && id != "" {
			subject.IDs[name] = id
		}
	}
	if len(subject.IDs) == 0 {
		return nil, nil
	}
	held := p.Held
	if held == nil {
		held = p.Service.WorkByIDs
	}
	walked := SubjectCatalog{Service: p.Service}.Walk(ctx, subject)
	var others []media.KnownFor
	for _, entry := range walked.Entries {
		if _, held := held(ctx, entry.Scene.IDs); held {
			continue
		}
		provider, externalID := CandidateID(entry.Scene.IDs)
		if externalID == "" {
			continue
		}
		other := media.KnownFor{Provider: provider, ExternalID: externalID, Kind: MediaType, Title: entry.Scene.Title, Year: int64(entry.Scene.Year), Role: RolePerformer, Lane: string(entry.Lane)}
		if len(entry.Scene.Images) > 0 {
			other.PosterURL = entry.Scene.Images[0].URL
		}
		others = append(others, other)
	}
	slices.SortStableFunc(others, func(a, b media.KnownFor) int { return int(b.Year - a.Year) })
	return others, nil
}
