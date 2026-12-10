package adult

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/media/works"
)

const (
	// newSceneWindow lets a follow also catch a scene that came out shortly before the follow was made.
	newSceneWindow = 14 * 24 * time.Hour
	// followBatch bounds what one run adds for one follow, so a catalog of thousands arrives over several runs in
	// bounded writes; the rest is found again, held ones skipped, by the next.
	followBatch = 200
)

// FollowPeople is the people store as a follow needs it.
type FollowPeople interface {
	ExternalIDFor(ctx context.Context, personID int64, provider string) (string, bool, error)
	Name(ctx context.Context, personID int64) (string, error)
}

// FollowStudios is the organisation store as a follow needs it.
type FollowStudios interface {
	OrganisationExternalID(ctx context.Context, organisationID int64, provider string) (string, bool, error)
}

// Following is the adult part of a follow, Whisparr's monitored performers and studios: the subject's whole catalog
// from every source, the titles out since the follow was made monitored and the older ones kept unmonitored (or all of
// them monitored for a back-catalogue follow).
type Following struct {
	Service Service
	Catalog Catalog
	People  FollowPeople
	Studios FollowStudios
	Now     func() time.Time
	// Held says the library holds a scene by its ids; nil asks the service.
	Held func(ctx context.Context, ids IDs) (int64, bool)
	// Sibling answers the library of the lane's kind beside the follow's own (a Movies library next to Scenes); nil keeps
	// every title in the follow's library.
	Sibling func(categoryID int64, lane Lane) (int64, bool)
	// Seeds carries the scenes a walk read to the add that follows it, so no scene is asked for again; nil asks again.
	Seeds *Seeds
}

// FollowLimit implements media.Following.
func (Following) FollowLimit(media.Follow) int { return followBatch }

// FollowCandidates implements media.Following: the subject's catalog, newest first.
func (f Following) FollowCandidates(ctx context.Context, follow media.Follow) ([]media.FollowCandidate, error) {
	subject, err := f.subjectOf(ctx, follow)
	if err != nil || len(subject.IDs) == 0 {
		return nil, err
	}
	since := time.Unix(follow.CreatedAt, 0).UTC().Add(-newSceneWindow).Format("2006-01-02")
	today := f.Now().Format("2006-01-02")
	held := f.Held
	if held == nil {
		held = f.Service.WorkByIDs
	}
	walked := SubjectCatalog{Service: f.Service}.Walk(ctx, subject)
	entries := slices.Clone(walked.Entries)
	slices.SortStableFunc(entries, func(a, b CatalogEntry) int { return -strings.Compare(a.Scene.Date, b.Scene.Date) })
	f.Seeds.reset()
	candidates := make([]media.FollowCandidate, 0, len(entries))
	for _, entry := range entries {
		scene := entry.Scene
		if scene.Date > today {
			continue
		}
		provider, externalID := CandidateID(scene.IDs)
		if externalID == "" {
			continue
		}
		candidate := media.FollowCandidate{
			Provider: provider, ExternalID: externalID, Title: scene.Title, Year: int64(scene.Year), Role: roleOf(follow),
			Unmonitored: !follow.BackCatalogue && (scene.Date == "" || scene.Date < since),
		}
		if entry.Lane != LaneScenes {
			candidate.Lane = string(entry.Lane)
		}
		if len(scene.Images) > 0 {
			candidate.PosterURL = scene.Images[0].URL
		}
		_, candidate.Held = held(ctx, scene.IDs)
		if !candidate.Held {
			f.Seeds.put(provider, externalID, scene)
		}
		candidates = append(candidates, candidate)
	}
	return candidates, nil
}

// subjectOf is the follow's performer or studio by its id at every server that has one.
func (f Following) subjectOf(ctx context.Context, follow media.Follow) (CatalogSubject, error) {
	subject := CatalogSubject{Performer: follow.SubjectType == "person", IDs: map[string]string{}}
	if subject.Performer {
		name, err := f.People.Name(ctx, follow.SubjectID)
		if err != nil {
			return CatalogSubject{}, err
		}
		subject.Name = name
	}
	for _, name := range serverOrder {
		var id string
		var found bool
		var err error
		switch follow.SubjectType {
		case "person":
			id, found, err = f.People.ExternalIDFor(ctx, follow.SubjectID, performerProvider(name))
		case "organisation":
			id, found, err = f.Studios.OrganisationExternalID(ctx, follow.SubjectID, studioProvider(name))
		}
		if err != nil {
			return CatalogSubject{}, err
		}
		if found && id != "" {
			subject.IDs[name] = id
		}
	}
	return subject, nil
}

func roleOf(follow media.Follow) string {
	if follow.SubjectType == "person" {
		return RolePerformer
	}
	return ""
}

// AddFollowed implements media.Following: added as the add dialog adds it, monitored unless the follow keeps it
// as catalog only, never past an exclusion.
func (f Following) AddFollowed(ctx context.Context, follow media.Follow, candidate media.FollowCandidate) error {
	catalog := works.Catalog{Source: catalogSource{service: f.Catalog.Service, seeds: f.Seeds}, Categories: f.Catalog.Categories, DefaultProfileID: f.Catalog.DefaultProfileID}
	categoryID := follow.CategoryID
	if f.Sibling != nil && candidate.Lane != "" {
		if sibling, ok := f.Sibling(categoryID, Lane(candidate.Lane)); ok {
			categoryID = sibling
		}
	}
	_, err := catalog.AddWork(ctx, media.AddRequest{
		CategoryID: categoryID, Kind: MediaType, Provider: candidate.Provider, ExternalID: candidate.ExternalID, Monitored: !candidate.Unmonitored,
	})
	if err != nil {
		return fmt.Errorf("adult: add followed scene: %w", err)
	}
	return nil
}
