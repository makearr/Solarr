package adult

import (
	"context"
	"slices"

	"github.com/makearr/Solarr/internal/media"
)

// PerformerScenes is the adult type's part of a performer's page: their titles at every provider, those the library holds marked with their work.
type PerformerScenes struct {
	Service Service
	People  FollowPeople
	// Studios answers a studio's ids at the servers; nil lists no studio's titles.
	Studios FollowStudios
	// Held says the library holds a scene by its ids; nil asks the service.
	Held func(ctx context.Context, ids IDs) (int64, bool)
}

// KnownFor implements media.Profiling: every title any provider lists for the performer, newest first, each in its lane;
// the ones the library holds carry their work.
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
	return p.catalogOf(ctx, subject)
}

// OrganisationKnownFor implements media.OrganisationProfiling: every title any provider lists for the studio, in its lane.
func (p PerformerScenes) OrganisationKnownFor(ctx context.Context, organisationID, _ int64) ([]media.KnownFor, error) {
	if p.Studios == nil {
		return nil, nil
	}
	subject := CatalogSubject{IDs: map[string]string{}}
	for _, name := range serverOrder {
		id, found, err := p.Studios.OrganisationExternalID(ctx, organisationID, studioProvider(name))
		if err != nil {
			return nil, err
		}
		if found && id != "" {
			subject.IDs[name] = id
		}
	}
	return p.catalogOf(ctx, subject)
}

// catalogOf walks the subject's whole catalog and lists it, newest first, with the held titles marked.
func (p PerformerScenes) catalogOf(ctx context.Context, subject CatalogSubject) ([]media.KnownFor, error) {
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
		workID, isHeld := held(ctx, entry.Scene.IDs)
		provider, externalID := CandidateID(entry.Scene.IDs)
		if externalID == "" {
			continue
		}
		other := media.KnownFor{Provider: provider, ExternalID: externalID, Kind: MediaType, Title: entry.Scene.Title, Year: int64(entry.Scene.Year), Lane: string(entry.Lane)}
		if subject.Performer {
			other.Role = RolePerformer
		}
		if isHeld {
			// A held title is listed too, marked with its work, so the page can say how many of a lane the library holds.
			other.WorkID = workID
		}
		if len(entry.Scene.Images) > 0 {
			other.PosterURL = entry.Scene.Images[0].URL
		}
		others = append(others, other)
	}
	slices.SortStableFunc(others, func(a, b media.KnownFor) int { return int(b.Year - a.Year) })
	return others, nil
}
