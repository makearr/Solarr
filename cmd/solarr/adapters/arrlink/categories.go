package arrlink

import (
	"context"
	"fmt"
	"strings"

	"github.com/makearr/Solarr/internal/db/settings"
)

// TakenCategories are the download client categories the connected *Arrs import from, lower-cased: what Solarr
// must leave alone. An *Arr that cannot be read is an error, never an empty answer.
func TakenCategories(ctx context.Context, cache *settings.Cache, clients LidarrClientFactory) (map[string]bool, error) {
	instances, err := cache.ArrInstances(ctx)
	if err != nil {
		return nil, err
	}
	taken := map[string]bool{}
	for _, instance := range instances {
		switch instance.App {
		case settings.ArrAppLidarr, settings.ArrAppSonarr, settings.ArrAppRadarr, settings.ArrAppReadarr, settings.ArrAppChaptarr, settings.ArrAppWhisparr:
		default:
			// Prowlarr imports nothing, and Mylar and Kapowarr do not say which categories they use.
			continue
		}
		key, err := cache.DecryptedAPIKey(ctx, instance.ID)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", instance.Name, err)
		}
		found, err := arrDownloadClients(ctx, instance.App, clients(instance.BaseURL, key.Reveal()))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", instance.Name, err)
		}
		for _, client := range found {
			if client.Category != "" {
				taken[strings.ToLower(client.Category)] = true
			}
		}
	}
	return taken, nil
}
