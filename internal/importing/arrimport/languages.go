package arrimport

import (
	"context"
	"slices"

	"github.com/makearr/Solarr/internal/platform/language"
)

// languageNamed is the language field of a Radarr quality profile or the cutoff of a Sonarr language profile.
type languageNamed struct {
	Name string `json:"name"`
}

// unique adds the codes of names to codes in order, each once.
func unique(codes []string, names ...string) []string {
	for _, name := range names {
		if code := language.Code(name); code != "" && !slices.Contains(codes, code) {
			codes = append(codes, code)
		}
	}
	return codes
}

// Languages are the languages the instance's quality profiles ask for, in profile order: the language of each Radarr
// quality profile. Empty for the many profiles that take any.
func (c RadarrClient) Languages(ctx context.Context) ([]string, error) {
	var profiles []struct {
		Language languageNamed `json:"language"`
	}
	if err := c.inner.get(ctx, "/api/v3/qualityprofile", &profiles); err != nil {
		return nil, err
	}
	var codes []string
	for _, profile := range profiles {
		codes = unique(codes, profile.Language.Name)
	}
	return codes, nil
}

// Languages are the cutoff languages of Sonarr v3's language profiles, in profile order; Sonarr v4 has none and the call fails.
func (c SonarrClient) Languages(ctx context.Context) ([]string, error) {
	var profiles []struct {
		Cutoff languageNamed `json:"cutoff"`
	}
	if err := c.inner.get(ctx, "/api/v3/languageprofile", &profiles); err != nil {
		return nil, err
	}
	var codes []string
	for _, profile := range profiles {
		codes = unique(codes, profile.Cutoff.Name)
	}
	return codes, nil
}
