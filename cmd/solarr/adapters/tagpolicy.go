package adapters

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/db/store"
)

// TagPolicies implements apiserver.TagPolicies.
type TagPolicies struct {
	Policies library.TagPolicies
	Tags     library.People
	Settings *settings.Cache
	Works    library.Works
	Filters  library.ReleaseFilters
	Store    *store.Store
}

func (a TagPolicies) requireTag(ctx context.Context, tagID int64) error {
	_, known, err := a.Tags.TagName(ctx, tagID)
	if err == nil && !known {
		return apiserver.ErrTagNotFound
	}
	return err
}

// Get implements apiserver.TagPolicies.
func (a TagPolicies) Get(ctx context.Context, tagID int64) (gen.TagPolicy, error) {
	if err := a.requireTag(ctx, tagID); err != nil {
		return gen.TagPolicy{}, err
	}
	policy, err := a.Policies.Of(ctx, tagID)
	if err != nil {
		return gen.TagPolicy{}, err
	}
	return gen.TagPolicy{IndexerIds: policy.IndexerIDs, QualityProfileIds: policy.ProfileIDs, WebhookIds: policy.WebhookIDs}, nil
}

// Set implements apiserver.TagPolicies.
func (a TagPolicies) Set(ctx context.Context, tagID int64, policy gen.TagPolicy) error {
	if err := a.requireTag(ctx, tagID); err != nil {
		return err
	}
	indexers, err := a.Settings.Indexers(ctx)
	if err != nil {
		return err
	}
	for _, id := range policy.IndexerIds {
		if !slices.ContainsFunc(indexers, func(indexer settings.Indexer) bool { return indexer.ID == id }) {
			return fmt.Errorf("%w: no indexer %d", apiserver.ErrInvalidChoice, id)
		}
	}
	chosen := map[string]bool{}
	for _, id := range policy.QualityProfileIds {
		profile, found := a.Settings.Snapshot().QualityProfile(id)
		if !found {
			return fmt.Errorf("%w: no quality profile %d", apiserver.ErrInvalidChoice, id)
		}
		if chosen[profile.MediaType] {
			return fmt.Errorf("%w: a tag chooses one quality profile of a media type", apiserver.ErrInvalidChoice)
		}
		chosen[profile.MediaType] = true
	}
	for _, id := range policy.WebhookIds {
		if _, err := a.Settings.WebhookByID(ctx, id); err != nil {
			return fmt.Errorf("%w: no webhook %d", apiserver.ErrInvalidChoice, id)
		}
	}
	return a.Policies.Replace(ctx, tagID, library.TagPolicy{IndexerIDs: policy.IndexerIds, ProfileIDs: policy.QualityProfileIds, WebhookIDs: policy.WebhookIds})
}

// Effects implements apiserver.TagPolicies.
func (a TagPolicies) Effects(ctx context.Context, workID int64) (gen.TagEffects, error) {
	effects := gen.TagEffects{Tags: []gen.TagEffect{}}
	mediaType, err := a.Works.MediaTypeOf(ctx, workID)
	if errors.Is(err, sql.ErrNoRows) {
		return effects, apiserver.ErrWorkUnknown
	}
	if err != nil {
		return effects, err
	}
	own, err := a.Filters.List(ctx, workID)
	if err != nil {
		return effects, err
	}
	effects.OwnReleaseFilters = len(own) > 0
	if effects.OwnProfile, err = a.Policies.HasProfileOverride(ctx, workID); err != nil {
		return effects, err
	}
	tags, err := library.TagsInEffect(ctx, a.Store, workID)
	if err != nil {
		return effects, err
	}
	indexers, err := a.Settings.Indexers(ctx)
	if err != nil {
		return effects, err
	}
	webhooks, err := a.Settings.Webhooks(ctx)
	if err != nil {
		return effects, err
	}
	// The first tag with a profile of this media type decides, as in judge.LibraryProfiles.
	decided := effects.OwnProfile
	for _, tag := range tags {
		effect := gen.TagEffect{Id: tag.ID, Name: tag.Name, Via: tag.Via, Indexers: []string{}, Webhooks: []string{}}
		rules, err := a.Filters.ListOfSubject(ctx, library.Subject{Type: library.SubjectTag, ID: tag.ID})
		if err != nil {
			return effects, err
		}
		effect.ReleaseFilters = len(rules) > 0
		policy, err := a.Policies.Of(ctx, tag.ID)
		if err != nil {
			return effects, err
		}
		for _, indexer := range indexers {
			if slices.Contains(policy.IndexerIDs, indexer.ID) {
				effect.Indexers = append(effect.Indexers, indexer.Name)
			}
		}
		for _, webhook := range webhooks {
			if slices.Contains(policy.WebhookIDs, webhook.ID) {
				effect.Webhooks = append(effect.Webhooks, webhook.Name)
			}
		}
		for _, id := range policy.ProfileIDs {
			if profile, found := a.Settings.Snapshot().QualityProfile(id); found && profile.MediaType == mediaType {
				effect.QualityProfile, effect.ProfileOverruled = profile.Name, decided
				decided = true
				break
			}
		}
		if effect.ReleaseFilters || effect.QualityProfile != "" || len(effect.Indexers) > 0 || len(effect.Webhooks) > 0 {
			effects.Tags = append(effects.Tags, effect)
		}
	}
	return effects, nil
}

// SubjectTags implements apiserver.TagPolicies.
func (a TagPolicies) SubjectTags(ctx context.Context, subject string, id int64) ([]string, error) {
	of := library.Subject{Type: subject, ID: id}
	if err := (WorkReleaseFilters{Filters: a.Filters}).requireSubject(ctx, of); err != nil {
		return nil, err
	}
	tags, err := a.Tags.SubjectUserTags(ctx, of)
	if err != nil {
		return nil, err
	}
	names := make([]string, len(tags))
	for i, tag := range tags {
		names[i] = tag.Name
	}
	return names, nil
}

// SetSubjectTags implements apiserver.TagPolicies.
func (a TagPolicies) SetSubjectTags(ctx context.Context, subject string, id int64, names []string) error {
	of := library.Subject{Type: subject, ID: id}
	if err := (WorkReleaseFilters{Filters: a.Filters}).requireSubject(ctx, of); err != nil {
		return err
	}
	// Neither belongs to a media type, so their tags are free labels.
	err := a.Tags.SetSubjectUserTags(ctx, of, "", names)
	if errors.Is(err, library.ErrTagName) {
		return fmt.Errorf("%w: a tag needs a letter or a digit", apiserver.ErrInvalidChoice)
	}
	return err
}
