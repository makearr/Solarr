package library

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// TagInEffect is a tag whose policies apply to a work.
type TagInEffect struct {
	ID   int64
	Name string
	// Via names the person or organisation the work has it from, "" for a tag on the work itself.
	Via string
	// Depth is how far up the tag tree it sits from the tag that was assigned.
	Depth int64
}

// TagsInEffect answers a work's tags in the order they decide: its own before inherited, the nearer in the tree
// before the further, then by name.
func TagsInEffect(ctx context.Context, opened *store.Store, workID int64) ([]TagInEffect, error) {
	rows, err := librarydb.New(opened.Read()).ListTagsInEffectOnWork(ctx, workID)
	if err != nil {
		return nil, fmt.Errorf("library: list tags in effect on work %d: %w", workID, err)
	}
	seen := make(map[int64]bool, len(rows))
	tags := make([]TagInEffect, 0, len(rows))
	for _, row := range rows {
		if !seen[row.ID] {
			seen[row.ID] = true
			tags = append(tags, TagInEffect{ID: row.ID, Name: row.Name, Via: row.Via, Depth: row.Depth})
		}
	}
	return tags, nil
}

// TagPolicies are what an administrator put on tags.
type TagPolicies struct{ store *store.Store }

// NewTagPolicies builds it over an open library store.
func NewTagPolicies(opened *store.Store) TagPolicies { return TagPolicies{store: opened} }

// TagPolicy is what one tag does to the items carrying it, beside its release filters.
type TagPolicy struct {
	// IndexerIDs are the indexers limited to the tag.
	IndexerIDs []int64
	// ProfileIDs are the quality profiles the tag chooses, at most one per media type.
	ProfileIDs []int64
	// WebhookIDs are the webhooks limited to the tag.
	WebhookIDs []int64
}

// Of answers a tag's policy.
func (p TagPolicies) Of(ctx context.Context, tagID int64) (TagPolicy, error) {
	indexers, err := librarydb.New(p.store.Read()).ListIndexersOfTag(ctx, tagID)
	if err != nil {
		return TagPolicy{}, fmt.Errorf("library: indexers of tag %d: %w", tagID, err)
	}
	profiles, err := librarydb.New(p.store.Read()).ListProfilesOfTag(ctx, tagID)
	if err != nil {
		return TagPolicy{}, fmt.Errorf("library: quality profiles of tag %d: %w", tagID, err)
	}
	webhooks, err := librarydb.New(p.store.Read()).ListWebhooksOfTag(ctx, tagID)
	if err != nil {
		return TagPolicy{}, fmt.Errorf("library: webhooks of tag %d: %w", tagID, err)
	}
	return TagPolicy{IndexerIDs: indexers, ProfileIDs: profiles, WebhookIDs: webhooks}, nil
}

// Replace makes policy the tag's whole policy.
func (p TagPolicies) Replace(ctx context.Context, tagID int64, policy TagPolicy) error {
	err := p.store.Write(ctx, store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		if err := queries.DeleteIndexersOfTag(ctx, tagID); err != nil {
			return err
		}
		for _, indexer := range policy.IndexerIDs {
			if err := queries.AddTagIndexer(ctx, librarydb.AddTagIndexerParams{TagID: tagID, IndexerID: indexer}); err != nil {
				return err
			}
		}
		if err := queries.DeleteProfilesOfTag(ctx, tagID); err != nil {
			return err
		}
		for _, profile := range policy.ProfileIDs {
			if err := queries.AddTagProfile(ctx, librarydb.AddTagProfileParams{TagID: tagID, QualityProfileID: profile}); err != nil {
				return err
			}
		}
		if err := queries.DeleteWebhooksOfTag(ctx, tagID); err != nil {
			return err
		}
		for _, webhook := range policy.WebhookIDs {
			if err := queries.AddTagWebhook(ctx, librarydb.AddTagWebhookParams{TagID: tagID, WebhookID: webhook}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("library: replace policy of tag %d: %w", tagID, err)
	}
	return nil
}

// WithheldIndexers answers the indexers a work may not use: those limited to tags none of which it has in effect.
func WithheldIndexers(ctx context.Context, opened *store.Store, workID int64) (map[int64]bool, error) {
	rows, err := librarydb.New(opened.Read()).ListTagIndexerLinks(ctx)
	if err != nil {
		return nil, fmt.Errorf("library: list tag indexers: %w", err)
	}
	links := make([]tagLink, len(rows))
	for i, row := range rows {
		links[i] = tagLink{tag: row.TagID, target: row.IndexerID}
	}
	return withheldBy(ctx, opened, workID, links)
}

// WithheldWebhooks answers the webhooks that do not hear of a work, by the same rule as WithheldIndexers.
func (p TagPolicies) WithheldWebhooks(ctx context.Context, workID int64) (map[int64]bool, error) {
	rows, err := librarydb.New(p.store.Read()).ListTagWebhookLinks(ctx)
	if err != nil {
		return nil, fmt.Errorf("library: list tag webhooks: %w", err)
	}
	links := make([]tagLink, len(rows))
	for i, row := range rows {
		links[i] = tagLink{tag: row.TagID, target: row.WebhookID}
	}
	return withheldBy(ctx, p.store, workID, links)
}

// tagLink limits something to a tag.
type tagLink struct{ tag, target int64 }

func withheldBy(ctx context.Context, opened *store.Store, workID int64, links []tagLink) (map[int64]bool, error) {
	if len(links) == 0 {
		return nil, nil
	}
	tags, err := TagsInEffect(ctx, opened, workID)
	if err != nil {
		return nil, err
	}
	carried := make(map[int64]bool, len(tags))
	for _, tag := range tags {
		carried[tag.ID] = true
	}
	withheld := make(map[int64]bool, len(links))
	for _, link := range links {
		kept, seen := withheld[link.target]
		withheld[link.target] = (!seen || kept) && !carried[link.tag]
	}
	return withheld, nil
}

// WithheldIndexers is WithheldIndexers of the work an item wants.
func (d Desired) WithheldIndexers(ctx context.Context, itemID int64) (map[int64]bool, error) {
	item, err := d.Get(ctx, itemID)
	if err != nil {
		return nil, err
	}
	return WithheldIndexers(ctx, d.store, item.WorkID)
}

// TagProfile is a quality profile the tags in effect on a work choose.
type TagProfile struct {
	ProfileID int64
	Tag       TagInEffect
}

// ProfilesByTag answers the profiles the work's tags choose among those usable, the deciding one first.
func ProfilesByTag(ctx context.Context, opened *store.Store, workID int64, usable func(profileID int64) bool) ([]TagProfile, error) {
	links, err := librarydb.New(opened.Read()).ListTagProfileLinks(ctx)
	if err != nil {
		return nil, fmt.Errorf("library: list tag profiles: %w", err)
	}
	if len(links) == 0 {
		return nil, nil
	}
	tags, err := TagsInEffect(ctx, opened, workID)
	if err != nil {
		return nil, err
	}
	var chosen []TagProfile
	for _, tag := range tags {
		for _, link := range links {
			if link.TagID == tag.ID && usable(link.QualityProfileID) {
				chosen = append(chosen, TagProfile{ProfileID: link.QualityProfileID, Tag: tag})
			}
		}
	}
	return chosen, nil
}

// TagProfile is the profile the tags of an item's work choose among those usable, 0 for none.
func (d Desired) TagProfile(ctx context.Context, itemID int64, usable func(profileID int64) bool) (int64, error) {
	item, err := d.Get(ctx, itemID)
	if err != nil {
		return 0, err
	}
	chosen, err := ProfilesByTag(ctx, d.store, item.WorkID, usable)
	if err != nil || len(chosen) == 0 {
		return 0, err
	}
	return chosen[0].ProfileID, nil
}

// HasProfileOverride says whether something of the work chose a quality profile itself, which beats a tag's.
func (p TagPolicies) HasProfileOverride(ctx context.Context, workID int64) (bool, error) {
	count, err := librarydb.New(p.store.Read()).CountProfileOverridesOfWork(ctx, workID)
	if err != nil {
		return false, fmt.Errorf("library: profile overrides of work %d: %w", workID, err)
	}
	return count > 0, nil
}
