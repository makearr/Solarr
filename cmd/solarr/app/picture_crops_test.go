package app

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/storetest"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/migrations"
)

// fileCovers is a media type taking work 7's picture from its files: it counts the remakes and serves one page.
type fileCovers struct{ remade []int64 }

func (f *fileCovers) EmbeddedPicture(_ context.Context, workID int64) ([]byte, error) {
	if workID != 7 {
		return nil, errors.New("no page")
	}
	return []byte("\x89PNG\r\n\x1a\npage"), nil
}

func (f *fileCovers) RemakeEmbeddedPicture(_ context.Context, workID int64) error {
	f.remade = append(f.remade, workID)
	return nil
}

func cropStore(t *testing.T) library.ImageCrops {
	t.Helper()
	directory := t.TempDir()
	opened, err := storetest.Open(t, clock.NewFakeAtEpoch(), store.Config{
		Name: "library", Path: filepath.Join(directory, "library.db"), Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = opened.Close() })
	owner, err := migrations.Library()
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(t.Context(), opened, directory, owner); err != nil {
		t.Fatal(err)
	}
	return library.NewImageCrops(opened)
}

func embeddedCrops(t *testing.T, covers *fileCovers) imageCrops {
	return imageCrops{
		Store: cropStore(t), Clock: clock.NewFakeAtEpoch(),
		Embedded: func(_ context.Context, workID int64) (media.EmbeddedPicturing, bool) {
			return covers, workID == 7 || workID == 8
		},
	}
}

func TestImageCrops_AnEmbeddedAddressIsRemadeByItsMediaTypeAlone(t *testing.T) {
	covers := &fileCovers{}
	crops := embeddedCrops(t, covers)
	crop := apiserver.ImageCropView{X: 0.1, Y: 0, Width: 0.5, Height: 0.75}
	// No provider cache and no music: reaching either would panic.
	if err := crops.Set(t.Context(), "embedded:work-7", crop, apiserver.ImageSubject{Type: "work", ID: 7}); err != nil {
		t.Fatal(err)
	}
	got, found, err := crops.Get(t.Context(), "embedded:work-7")
	if err != nil || !found || got != crop {
		t.Fatalf("Get = %+v, %v, %v, want %+v", got, found, err, crop)
	}
	if err := crops.Delete(t.Context(), "embedded:work-7", apiserver.ImageSubject{}); err != nil {
		t.Fatal(err)
	}
	if len(covers.remade) != 2 || covers.remade[0] != 7 || covers.remade[1] != 7 {
		t.Fatalf("remade = %v, want work 7 after the crop and after its removal", covers.remade)
	}
}

func TestImageCrops_AnEmbeddedAddressNoMediaTypeReadsIsRefusedBeforeItIsKept(t *testing.T) {
	covers := &fileCovers{}
	crops := embeddedCrops(t, covers)
	err := crops.Set(t.Context(), "embedded:work-9", apiserver.ImageCropView{Width: 0.5, Height: 0.5}, apiserver.ImageSubject{})
	if !errors.Is(err, apiserver.ErrImageNotAllowed) {
		t.Fatalf("Set = %v, want ErrImageNotAllowed", err)
	}
	if _, found, _ := crops.Get(t.Context(), "embedded:work-9"); found || len(covers.remade) != 0 {
		t.Fatalf("a refused crop was kept (%v) or remade %v", found, covers.remade)
	}
	if _, _, err := (imageCrops{}).Original(t.Context(), "embedded:work-7"); !errors.Is(err, apiserver.ErrImageNotAllowed) {
		t.Fatalf("Original without media types = %v, want ErrImageNotAllowed", err)
	}
}

func TestImageCrops_TheOriginalOfAnEmbeddedAddressIsTheMediaTypesPage(t *testing.T) {
	crops := embeddedCrops(t, &fileCovers{})
	type original struct {
		Bytes, ContentType string
		Err                error
	}
	read := func(address string) original {
		source, contentType, err := crops.Original(t.Context(), address)
		return original{string(source), contentType, err}
	}
	if got, want := read("embedded:work-7"), (original{"\x89PNG\r\n\x1a\npage", "image/png", nil}); got != want {
		t.Fatalf("Original = %+v, want %+v", got, want)
	}
	if got, want := read("embedded:work-8"), (original{Err: apiserver.ErrImageUnavailable}); got != want {
		t.Fatalf("Original of a work without a page = %+v, want %+v", got, want)
	}
}
