package settings

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"

	"github.com/makearr/Solarr/internal/db/store/gen/settingsdb"
	"github.com/makearr/Solarr/internal/platform/config"
	"github.com/makearr/Solarr/internal/platform/secrets"
)

// The subtitle providers Solarr can ask.
const (
	SubtitleOpenSubtitles = "opensubtitles"
	SubtitlePodnapisi     = "podnapisi"
	SubtitleAddic7ed      = "addic7ed"
	SubtitleSubdl         = "subdl"
	SubtitleSubsource     = "subsource"
)

// SubtitleProvider describes one provider and what an account for it is.
type SubtitleProvider struct {
	Key   string
	Label string
	// Account says what the sealed credentials hold; empty when the provider needs none.
	Account string
	// TVOnly marks a provider that lists episodes only.
	TVOnly bool
}

// SubtitleProviders are the providers in the order they are asked.
var SubtitleProviders = []SubtitleProvider{
	{Key: SubtitleOpenSubtitles, Label: "OpenSubtitles.com", Account: "api key:username:password"},
	{Key: SubtitlePodnapisi, Label: "Podnapisi"},
	{Key: SubtitleSubdl, Label: "Subdl", Account: "api key"},
	{Key: SubtitleSubsource, Label: "Subsource", Account: "api key"},
	{Key: SubtitleAddic7ed, Label: "Addic7ed", Account: "cookie of a signed-in browser", TVOnly: true},
}

// SubtitleProfile is what one library wants for subtitles: languages in order of preference, how forced and hearing-impaired
// tracks count, and the least score a downloaded subtitle may have.
type SubtitleProfile struct {
	CategoryID      int64
	Enabled         bool
	Languages       []string
	Forced          string
	HearingImpaired string
	MinScore        int
}

// DefaultSubtitleMinScore is the least score a profile starts with.
const DefaultSubtitleMinScore = 60

var languageCode = regexp.MustCompile(`^[a-z]{2}$`)

const maxSubtitleLanguages = 8

// SubtitleProfiles answers every library's profile, a library without one off.
func (c *Cache) SubtitleProfiles(ctx context.Context) ([]SubtitleProfile, error) {
	rows, err := c.queries.ListCategorySubtitle(ctx)
	if err != nil {
		return nil, fmt.Errorf("settings: subtitle profiles: %w", err)
	}
	saved := map[int64]settingsdb.CategorySubtitle{}
	for _, row := range rows {
		saved[row.CategoryID] = row
	}
	var out []SubtitleProfile
	for _, category := range c.Snapshot().Categories() {
		one := SubtitleProfile{CategoryID: category.ID, Forced: "ignore", HearingImpaired: "any", MinScore: DefaultSubtitleMinScore, Languages: []string{}}
		if row, found := saved[category.ID]; found {
			one.Enabled, one.Forced, one.HearingImpaired, one.MinScore = row.Enabled == 1, row.Forced, row.HearingImpaired, int(row.MinScore)
			if err := json.Unmarshal([]byte(row.LanguagesJson), &one.Languages); err != nil {
				return nil, fmt.Errorf("settings: subtitle languages of library %d: %w", category.ID, err)
			}
		}
		out = append(out, one)
	}
	return out, nil
}

// SubtitleLibrary is a library's profile with what a screen shows beside it.
type SubtitleLibrary struct {
	SubtitleProfile
	Name      string
	MediaType string
}

// SubtitleLibraries answers every library with its profile.
func (c *Cache) SubtitleLibraries(ctx context.Context) ([]SubtitleLibrary, error) {
	profiles, err := c.SubtitleProfiles(ctx)
	if err != nil {
		return nil, err
	}
	snapshot := c.Snapshot()
	out := make([]SubtitleLibrary, 0, len(profiles))
	for _, profile := range profiles {
		if category, found := snapshot.Category(profile.CategoryID); found {
			out = append(out, SubtitleLibrary{SubtitleProfile: profile, Name: category.Name, MediaType: category.MediaType})
		}
	}
	return out, nil
}

// SetSubtitleProfile validates and saves one library's profile.
func (c *Cache) SetSubtitleProfile(ctx context.Context, profile SubtitleProfile) error {
	if _, found := c.Snapshot().Category(profile.CategoryID); !found {
		return fmt.Errorf("%w: category %d", ErrNotFound, profile.CategoryID)
	}
	var problems config.Problems
	if len(profile.Languages) > maxSubtitleLanguages {
		problems = append(problems, config.Problem{Path: "languages", Value: fmt.Sprint(len(profile.Languages)), Expectation: "at most 8 languages"})
	}
	for index, language := range profile.Languages {
		if !languageCode.MatchString(language) || slices.Index(profile.Languages, language) != index {
			problems = append(problems, config.Problem{Path: "languages", Value: language, Expectation: "each language once, as a two-letter code such as en"})
		}
	}
	if !slices.Contains([]string{"ignore", "also"}, profile.Forced) {
		problems = append(problems, config.Problem{Path: "forced", Value: profile.Forced, Expectation: "ignore or also"})
	}
	if !slices.Contains([]string{"ignore", "only", "any"}, profile.HearingImpaired) {
		problems = append(problems, config.Problem{Path: "hearing_impaired", Value: profile.HearingImpaired, Expectation: "ignore, only or any"})
	}
	if profile.MinScore < 0 || profile.MinScore > 100 {
		problems = append(problems, config.Problem{Path: "min_score", Value: fmt.Sprint(profile.MinScore), Expectation: "0 to 100"})
	}
	if len(problems) > 0 {
		return problems
	}
	languages, err := json.Marshal(append([]string{}, profile.Languages...))
	if err != nil {
		return fmt.Errorf("settings: subtitle languages: %w", err)
	}
	return c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return queries.UpsertCategorySubtitle(ctx, settingsdb.UpsertCategorySubtitleParams{
			CategoryID: profile.CategoryID, Enabled: boolToInt(profile.Enabled), LanguagesJson: string(languages),
			Forced: profile.Forced, HearingImpaired: profile.HearingImpaired, MinScore: int64(profile.MinScore),
		})
	})
}

// SubtitleProviderState is a provider's switch and whether credentials are stored for it.
type SubtitleProviderState struct {
	Provider       string
	Enabled        bool
	HasCredentials bool
}

// SubtitleProviderStates answers every known provider, off and without credentials until stored.
func (c *Cache) SubtitleProviderStates(ctx context.Context) ([]SubtitleProviderState, error) {
	rows, err := c.queries.ListSubtitleProviders(ctx)
	if err != nil {
		return nil, fmt.Errorf("settings: subtitle providers: %w", err)
	}
	saved := map[string]settingsdb.SubtitleProvider{}
	for _, row := range rows {
		saved[row.Provider] = row
	}
	out := make([]SubtitleProviderState, len(SubtitleProviders))
	for index, provider := range SubtitleProviders {
		row := saved[provider.Key]
		out[index] = SubtitleProviderState{Provider: provider.Key, Enabled: row.Enabled == 1, HasCredentials: len(row.Credentials) > 0}
	}
	return out, nil
}

// SetSubtitleProvider switches a provider and, when credentials is not nil, replaces its sealed credentials (an empty secret clears them).
func (c *Cache) SetSubtitleProvider(ctx context.Context, provider string, enabled bool, credentials *secrets.Secret) error {
	known := slices.ContainsFunc(SubtitleProviders, func(one SubtitleProvider) bool { return one.Key == provider })
	if !known {
		return fmt.Errorf("%w: subtitle provider %q", ErrNotFound, provider)
	}
	current, err := c.sealedSubtitleCredentials(ctx, provider)
	if err != nil {
		return err
	}
	sealed := current
	if credentials != nil {
		if !credentials.IsZero() && c.cipher == nil {
			return ErrSecretsUnavailable
		}
		if sealed, err = c.sealOptional(*credentials); err != nil {
			return fmt.Errorf("settings: seal %s credentials: %w", provider, err)
		}
	}
	return c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return queries.UpsertSubtitleProvider(ctx, settingsdb.UpsertSubtitleProviderParams{Provider: provider, Enabled: boolToInt(enabled), Credentials: sealed})
	})
}

// SubtitleCredentials opens a provider's stored credentials; empty when none are stored.
func (c *Cache) SubtitleCredentials(ctx context.Context, provider string) (secrets.Secret, error) {
	sealed, err := c.sealedSubtitleCredentials(ctx, provider)
	if err != nil || len(sealed) == 0 {
		return "", err
	}
	if c.cipher == nil {
		return "", ErrSecretsUnavailable
	}
	opened, err := c.cipher.Open(sealed)
	if err != nil {
		return "", fmt.Errorf("settings: open %s credentials: %w", provider, err)
	}
	return opened, nil
}

// sealedSubtitleCredentials is the provider's credentials as stored; nil when it has no row.
func (c *Cache) sealedSubtitleCredentials(ctx context.Context, provider string) ([]byte, error) {
	row, err := c.queries.GetSubtitleProvider(ctx, provider)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("settings: subtitle provider %s: %w", provider, err)
	}
	return row.Credentials, nil
}
