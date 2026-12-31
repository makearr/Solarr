package instancelink

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/makearr/Solarr/internal/api/apiclient/gen"
	"github.com/makearr/Solarr/internal/platform/httpx"
)

// Picture asks for a picture the peer keeps by the address it was fetched from; false where it keeps none.
func (c *Client) Picture(ctx context.Context, address string) ([]byte, bool, error) {
	answer, err := c.api.GetFederationPictureWithResponse(ctx, &gen.GetFederationPictureParams{Address: address})
	if err != nil {
		var status *httpx.StatusError
		if errors.As(err, &status) && status.Status == http.StatusNotFound {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("instancelink: picture: %w", classify(err))
	}
	switch answer.StatusCode() {
	case http.StatusOK:
		return answer.Body, true, nil
	case http.StatusNotFound:
		return nil, false, nil
	}
	return nil, false, fmt.Errorf("instancelink: picture: %w: status %d", ErrAnswer, answer.StatusCode())
}
