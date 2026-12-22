package adapters

import (
	"context"
	"fmt"
	"slices"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
)

// TagPolicies implements apiserver.TagPolicies.
type TagPolicies struct {
	Policies library.TagPolicies
	Tags     library.People
	Settings *settings.Cache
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
