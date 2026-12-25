package instancelink

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/makearr/Solarr/internal/api/apiclient/gen"
	"github.com/makearr/Solarr/internal/platform/httpx"
)

// Offer asks to pair, or asks where an offered pairing stands; it answers whether the other side has approved.
func (c *Client) Offer(ctx context.Context, offer gen.FederationOffer) (bool, error) {
	answer, err := c.api.OfferFederationPairingWithResponse(ctx, offer)
	if err != nil {
		return false, fmt.Errorf("instancelink: offer: %w", classify(err))
	}
	if answer.JSON200 == nil {
		return false, fmt.Errorf("instancelink: offer: %w: status %d", ErrAnswer, answer.StatusCode())
	}
	return answer.JSON200.Accepted, nil
}

// Accepted tells the side that offered that an administrator approved.
func (c *Client) Accepted(ctx context.Context) error {
	answer, err := c.api.AcceptFederationPairingWithResponse(ctx)
	if err != nil {
		return fmt.Errorf("instancelink: accepted: %w", classify(err))
	}
	if answer.StatusCode() != http.StatusNoContent {
		return fmt.Errorf("instancelink: accepted: %w: status %d", ErrAnswer, answer.StatusCode())
	}
	return nil
}

// LinkPoll fetches the calls the other side has queued for this one.
func (c *Client) LinkPoll(ctx context.Context) ([]Request, error) {
	answer, err := c.api.PollFederationLinkWithResponse(ctx)
	if err != nil {
		return nil, fmt.Errorf("instancelink: poll: %w", classify(err))
	}
	if answer.JSON200 == nil {
		return nil, fmt.Errorf("instancelink: poll: %w: status %d", ErrAnswer, answer.StatusCode())
	}
	calls := make([]Request, 0, len(answer.JSON200.Requests))
	for _, one := range answer.JSON200.Requests {
		call := Request{ID: one.Id, Method: one.Method, Path: one.Path, Header: http.Header(one.Headers)}
		if one.Body != nil {
			call.Body = *one.Body
		}
		calls = append(calls, call)
	}
	return calls, nil
}

// LinkAnswer delivers the answer to a fetched call, its body streamed.
func (c *Client) LinkAnswer(ctx context.Context, id string, status int, header http.Header, body io.Reader) error {
	encoded := EncodeHeader(header)
	answer, err := c.api.AnswerFederationLinkWithBodyWithResponse(ctx, id,
		&gen.AnswerFederationLinkParams{Status: status, XSolarrAnswerHeaders: &encoded}, "application/octet-stream", body)
	if err != nil {
		return fmt.Errorf("instancelink: answer: %w", classify(err))
	}
	if answer.StatusCode() != http.StatusNoContent {
		return fmt.Errorf("instancelink: answer: %w: status %d", ErrAnswer, answer.StatusCode())
	}
	return nil
}

// Libraries asks which libraries this instance may read there.
func (c *Client) Libraries(ctx context.Context) ([]gen.FederationLibrary, error) {
	answer, err := c.api.ListFederationLibrariesWithResponse(ctx)
	if err != nil {
		return nil, fmt.Errorf("instancelink: libraries: %w", classify(err))
	}
	if answer.JSON200 == nil {
		return nil, fmt.Errorf("instancelink: libraries: %w: status %d", ErrAnswer, answer.StatusCode())
	}
	return answer.JSON200.Libraries, nil
}

// LibrarySample asks for the external ids of some works of one of its libraries.
func (c *Client) LibrarySample(ctx context.Context, libraryID int64) ([]map[string]string, error) {
	answer, err := c.api.SampleFederationLibraryWithResponse(ctx, libraryID)
	if err != nil {
		return nil, fmt.Errorf("instancelink: sample: %w", classify(err))
	}
	if answer.JSON200 == nil {
		return nil, fmt.Errorf("instancelink: sample: %w: status %d", ErrAnswer, answer.StatusCode())
	}
	return answer.JSON200.Works, nil
}

// Metadata asks for a provider's answer the peer keeps: ErrFetching while it is asking for it itself, false when it has
// none.
func (c *Client) Metadata(ctx context.Context, kind, externalID string) (CachedAnswer, bool, error) {
	answer, err := c.api.GetFederationMetadataWithResponse(ctx, &gen.GetFederationMetadataParams{Kind: kind, Id: externalID})
	if err != nil {
		var status *httpx.StatusError
		if errors.As(err, &status) && status.Status == http.StatusNotFound {
			return CachedAnswer{}, false, nil
		}
		return CachedAnswer{}, false, fmt.Errorf("instancelink: metadata: %w", classify(err))
	}
	switch answer.StatusCode() {
	case http.StatusOK:
		if answer.JSON200 == nil {
			break
		}
		return CachedAnswer{Source: answer.JSON200.Source, Body: answer.JSON200.Body, FetchedAt: answer.JSON200.FetchedAt}, true, nil
	case http.StatusAccepted:
		return CachedAnswer{}, false, ErrFetching
	case http.StatusNotFound:
		return CachedAnswer{}, false, nil
	}
	return CachedAnswer{}, false, fmt.Errorf("instancelink: metadata: %w: status %d", ErrAnswer, answer.StatusCode())
}
