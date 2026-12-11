package library_test

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

func TestOrganisationLogos_AChosenLogoSurvivesProvidersNamingOthers(t *testing.T) {
	opened, _ := newLibrary(t)
	result, err := opened.WriteDB().ExecContext(t.Context(), `INSERT INTO organisation (name, sort_name, kind) VALUES ('Example Net', 'example net', 'network')`)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := result.LastInsertId()
	name := func(logo string) {
		t.Helper()
		err := opened.Write(t.Context(), store.PrioNormal, func(ctx context.Context, tx *sql.Tx) error {
			return librarydb.New(tx).SetOrganisationLogo(ctx, librarydb.SetOrganisationLogoParams{Logo: logo, ID: id})
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	organisations := library.NewOrganisations(opened)
	check := func(step, wantCurrent string, wantAll []string) {
		t.Helper()
		current, all, err := organisations.Logos(t.Context(), id)
		if err != nil || current != wantCurrent || !slices.Equal(all, wantAll) {
			t.Errorf("%s: logos = %q %v, %v; want %q %v", step, current, all, err, wantCurrent, wantAll)
		}
	}
	name("https://img.example/a.png")
	name("https://img.example/b.png")
	name("https://img.example/b.png")
	check("two named", "https://img.example/b.png", []string{"https://img.example/b.png", "https://img.example/a.png"})

	if err := organisations.ChooseLogo(t.Context(), id, "https://img.example/a.png"); err != nil {
		t.Fatal(err)
	}
	name("https://img.example/c.png")
	check("a is chosen, c named later", "https://img.example/a.png", []string{"https://img.example/a.png", "https://img.example/b.png", "https://img.example/c.png"})
	if err := organisations.ChooseLogo(t.Context(), id, "https://img.example/zzz.png"); !errors.Is(err, library.ErrLogoNotNamed) {
		t.Errorf("an unnamed logo: %v, want ErrLogoNotNamed", err)
	}
}
