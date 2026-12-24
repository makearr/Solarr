package settings

import (
	"context"
	"fmt"

	"github.com/makearr/Solarr/internal/db/store/gen/settingsdb"
)

// Rule sends an event that meets its conditions to one webhook; 0 and "" are "any".
type Rule struct {
	ID                           int64
	Name, Event, MediaType       string
	Enabled                      bool
	CategoryID, TagID, WebhookID int64
	Reason                       string
	QualityProfileID             int64
	CreatedAt                    int64
}

// Rules lists every rule, oldest first.
func (c *Cache) Rules(ctx context.Context) ([]Rule, error) {
	rows, err := c.queries.ListRules(ctx)
	if err != nil {
		return nil, fmt.Errorf("settings: list rules: %w", err)
	}
	rules := make([]Rule, len(rows))
	for index, row := range rows {
		rules[index] = Rule{
			ID: row.ID, Name: row.Name, Enabled: row.Enabled == 1, Event: row.Event, CategoryID: row.CategoryID,
			MediaType: row.MediaType, TagID: row.TagID, Reason: row.Reason, QualityProfileID: row.QualityProfileID, WebhookID: row.WebhookID, CreatedAt: row.CreatedAt,
		}
	}
	return rules, nil
}

// SaveRule inserts a rule (ID 0) or replaces one; ErrNotFound when the one to replace is gone.
func (c *Cache) SaveRule(ctx context.Context, rule Rule, at int64) (int64, error) {
	id, changed := rule.ID, int64(1)
	err := c.writeRows(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		var err error
		if id == 0 {
			id, err = queries.InsertRule(ctx, settingsdb.InsertRuleParams{
				Name: rule.Name, Enabled: boolToInt(rule.Enabled), Event: rule.Event, CategoryID: rule.CategoryID, MediaType: rule.MediaType,
				TagID: rule.TagID, Reason: rule.Reason, QualityProfileID: rule.QualityProfileID, WebhookID: rule.WebhookID, CreatedAt: at,
			})
			return err
		}
		changed, err = queries.UpdateRule(ctx, settingsdb.UpdateRuleParams{
			Name: rule.Name, Enabled: boolToInt(rule.Enabled), Event: rule.Event, CategoryID: rule.CategoryID, MediaType: rule.MediaType,
			TagID: rule.TagID, Reason: rule.Reason, QualityProfileID: rule.QualityProfileID, WebhookID: rule.WebhookID, ID: id,
		})
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("settings: save rule: %w", err)
	}
	if changed == 0 {
		return 0, fmt.Errorf("%w: rule %d", ErrNotFound, id)
	}
	return id, nil
}

// DeleteRule removes a rule; ErrNotFound when there is none.
func (c *Cache) DeleteRule(ctx context.Context, id int64) error {
	var removed int64
	err := c.writeRows(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		var err error
		removed, err = queries.DeleteRule(ctx, id)
		return err
	})
	if err == nil && removed == 0 {
		return fmt.Errorf("%w: rule %d", ErrNotFound, id)
	}
	return err
}
