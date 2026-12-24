package model

import (
	"context"
	"encoding/json"
)

// QualityProfileNone says a release or file was judged and fits none of the profiles; 0 is "not judged".
const QualityProfileNone = -1

// QualityProfileOf is the quality profile a decision's components name.
func QualityProfileOf(componentsJSON string) int64 {
	var components []ScoreComponent
	if err := json.Unmarshal([]byte(componentsJSON), &components); err != nil {
		return 0
	}
	for _, component := range components {
		if component.ProfileID != 0 {
			return component.ProfileID
		}
	}
	return 0
}

type qualityProfileKey struct{}

// WithQualityProfile carries what an import judged of the files it is placing to whoever tells of them.
func WithQualityProfile(ctx context.Context, profileID int64) context.Context {
	return context.WithValue(ctx, qualityProfileKey{}, profileID)
}

// QualityProfileFrom is the profile ctx carries, 0 for none.
func QualityProfileFrom(ctx context.Context) int64 {
	id, _ := ctx.Value(qualityProfileKey{}).(int64)
	return id
}
