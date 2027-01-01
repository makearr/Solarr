package arrlink

import (
	"context"
	"testing"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/importing/arrimport"
	"github.com/makearr/Solarr/internal/importing/arrmap"
	"github.com/makearr/Solarr/internal/platform/secrets"
)

type laterImporter struct{ setupProbeImporter }

func (laterImporter) Preview(context.Context, arrimport.LidarrClient) (arrmap.PreviewSource, error) {
	return arrmap.PreviewSource{ItemKind: "artists"}, nil
}

func (laterImporter) PreviewItems(context.Context, arrimport.LidarrClient) (arrmap.PreviewSource, error) {
	return arrmap.PreviewSource{ItemKind: "artists", PartsPending: true, PartsExpected: 7}, nil
}

func TestArrPreview_LeavesThePartsForLaterOnlyWhenAsked(t *testing.T) {
	cache := newSetupCache(t)
	cipher, _ := secrets.New(make([]byte, 32))
	cache.EnableSecrets(cipher)
	instance, err := cache.CreateArrInstance(t.Context(), settings.ArrInstanceRequest{
		App: settings.ArrAppLidarr, Name: "L", BaseURL: "http://lidarr.local", Enabled: true,
	}, secrets.Secret("k"), 1)
	if err != nil {
		t.Fatal(err)
	}
	sync := ArrSync{
		Cache: cache, Progress: NewArrProgress(), Importers: map[settings.ArrApp]arrmap.Importer{settings.ArrAppLidarr: laterImporter{}},
		Lidarr: func(string, string) arrimport.LidarrClient { return lidarrServing("[]") },
	}
	for later, pending := range map[bool]bool{true: true, false: false} {
		preview, err := sync.Preview(t.Context(), instance.ID, apiserver.ArrSyncOptions{AlbumsLater: later})
		if err != nil || preview.PartsPending != pending || (preview.PartsExpected == 7) != pending {
			t.Errorf("albums later %t: pending %t of %d, %v", later, preview.PartsPending, preview.PartsExpected, err)
		}
	}
}
