package instancelink

import (
	"context"
	"fmt"

	"github.com/makearr/Solarr/internal/api/apiclient/gen"
)

// AnswerPlace is how far the exchange of cached answers has come; the zero value is its start.
type AnswerPlace struct {
	FetchedAt int64
	Kind, ID  string
}

// KeptAnswer is one cached answer with its key.
type KeptAnswer struct {
	Kind, ID string
	CachedAnswer
}

// Answers asks for a page of what the peer keeps, fetched after the place; none means it has no more.
func (c *Client) Answers(ctx context.Context, after AnswerPlace) ([]KeptAnswer, error) {
	answer, err := c.api.ListFederationMetadataWithResponse(ctx, &gen.ListFederationMetadataParams{AfterAt: &after.FetchedAt, AfterKind: &after.Kind, AfterId: &after.ID})
	if err != nil {
		return nil, fmt.Errorf("instancelink: answers: %w", classify(err))
	}
	if answer.JSON200 == nil {
		return nil, fmt.Errorf("instancelink: answers: %w: status %d", ErrAnswer, answer.StatusCode())
	}
	kept := make([]KeptAnswer, len(answer.JSON200.Entries))
	for at, one := range answer.JSON200.Entries {
		kept[at] = KeptAnswer{Kind: one.Kind, ID: one.Id, CachedAnswer: CachedAnswer{Source: one.Source, Body: one.Body, FetchedAt: one.FetchedAt}}
	}
	return kept, nil
}
