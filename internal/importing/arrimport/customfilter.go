package arrimport

import (
	"context"
	"encoding/json"
)

// CustomFilter is one filter a person saved in an *Arr's list; all its rules must hold.
type CustomFilter struct {
	ID int64 `json:"id"`
	// Type is the list it was saved in, such as "series" or "movieIndex".
	Type    string             `json:"type"`
	Label   string             `json:"label"`
	Filters []CustomFilterRule `json:"filters"`
}

// CustomFilterRule is one rule; Value is a list of accepted values, or one value.
type CustomFilterRule struct {
	Key   string          `json:"key"`
	Type  string          `json:"type"`
	Value json.RawMessage `json:"value"`
}

// CustomFilters answers the filters saved in the instance.
func (a app) CustomFilters(ctx context.Context) ([]CustomFilter, error) {
	return read[[]CustomFilter](ctx, a.inner, a.path("customfilter"))
}

// TagLabels answers the instance's tags, label by id.
func (a app) TagLabels(ctx context.Context) (map[int64]string, error) {
	tags, err := read[[]SonarrTag](ctx, a.inner, a.path("tag"))
	if err != nil {
		return nil, err
	}
	labels := make(map[int64]string, len(tags))
	for _, tag := range tags {
		labels[tag.ID] = tag.Label
	}
	return labels, nil
}

// Common is what every *Arr answers alike, under the API version of this one.
func (c LidarrClient) Common(version string) CommonClient {
	return CommonClient{app{inner: c, version: version}}
}

// CommonClient reads the resources every *Arr has.
type CommonClient struct{ app }
