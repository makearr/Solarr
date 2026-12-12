package library_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

func TestHeldPictures_AnAddressIsHeldOnlyWhenAWorkNamesItWhole(t *testing.T) {
	opened, _ := newLibrary(t)
	workID := refineWithReleaseMBID(t, library.NewIdentity(opened), "rg-held-1", "release-held-1")
	held := "https://cdn.studio.example/covers/a.jpg?size=big&v=2"
	encoded, err := json.Marshal([]map[string]string{{"kind": "poster", "url": held}})
	if err != nil {
		t.Fatal(err)
	}
	err = opened.Write(t.Context(), store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
		return librarydb.New(tx).SetWorkField(ctx, librarydb.SetWorkFieldParams{
			WorkID: workID, Field: "images", Provider: "stash", Value: sql.NullString{String: string(encoded), Valid: true},
		})
	})
	if err != nil {
		t.Fatalf("SetWorkField: %v", err)
	}
	pictures := library.NewHeldPictures(opened)
	for address, want := range map[string]bool{
		held: true,
		// A shorter address that is only the start of a held one is a stranger's.
		"https://cdn.studio.example/covers/a.jpg":         false,
		"https://cdn.studio.example/covers/a.jpg?size=b":  false,
		"https://other.example/covers/a.jpg?size=big&v=2": false,
	} {
		got, err := pictures.Holds(t.Context(), address)
		if err != nil || got != want {
			t.Errorf("Holds(%q) = %v, %v; want %v", address, got, err, want)
		}
	}
}

func TestHeldPictures_AnArtworkSourceCollectionPosterAndPersonImageAreHeldToo(t *testing.T) {
	opened, _ := newLibrary(t)
	err := opened.Write(t.Context(), store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
		for _, statement := range []string{
			`INSERT INTO artwork (subject_type, subject_id, kind, source_url, cache_key) VALUES ('work', 1, 'poster', 'https://a.example/1.jpg', 'k')`,
			`INSERT INTO collection (media_type, name, kind, source, added_at, poster_url) VALUES ('movie', 'C', 'franchise', 'tmdb', 1, 'https://b.example/2.jpg')`,
			`INSERT INTO person (name, sort_name, added_at, fields_json) VALUES ('P', 'p', 1, '{"image_url":"https://c.example/3.jpg"}')`,
		} {
			if _, err := tx.ExecContext(ctx, statement); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("seed: %v", err)
	}
	pictures := library.NewHeldPictures(opened)
	for _, address := range []string{"https://a.example/1.jpg", "https://b.example/2.jpg", "https://c.example/3.jpg"} {
		if got, err := pictures.Holds(t.Context(), address); err != nil || !got {
			t.Errorf("Holds(%q) = %v, %v; want true", address, got, err)
		}
	}
	if got, err := pictures.Holds(t.Context(), "https://d.example/4.jpg"); err != nil || got {
		t.Errorf("Holds of an unknown address = %v, %v; want false", got, err)
	}
}
