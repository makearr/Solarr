package music_test

import (
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
	"github.com/makearr/Solarr/internal/media/music"
)

func TestNamingContext_TellsSameNamedArtistsAndEditionsApart(t *testing.T) {
	names := music.Naming{
		RenameFiles: true,
		Formats: map[string]string{
			music.SlotArtistFolder:  "{Artist Name}[ ({Artist Disambiguation})]",
			music.SlotStandardTrack: "{Album Title}[ {Explicit}]/{track:00}",
		},
	}
	render := func(disambiguation, comment, advisory string) string {
		detail := library.WorkDetail{
			Work:    librarydb.Work{CanonicalTitle: "Nebo"},
			Credits: []library.Credit{{PersonName: "Katupoken", Role: music.CreditRoleArtist, Disambiguation: disambiguation}},
		}
		edition := library.EditionDetail{Disambiguation: comment, Advisory: advisory}
		facts, err := music.NamingContext(detail, edition, library.PartDetail{Part: librarydb.WorkPart{MediaRef: "disc1:track1"}}, "a.flac")
		if err != nil {
			t.Fatal(err)
		}
		path, _, err := names.RenderTrack(facts, 1, "a.flac")
		if err != nil {
			t.Fatal(err)
		}
		return path
	}

	for _, one := range []struct{ disambiguation, comment, advisory, want string }{
		{"UK band", "", "", "Katupoken (UK band)/Nebo/01.flac"},
		{"SE", "", "explicit", "Katupoken (SE)/Nebo [E]/01.flac"},
		{"", "clean", "", "Katupoken/Nebo [C]/01.flac"},
		// The stored mark wins over the comment.
		{"", "clean", "explicit", "Katupoken/Nebo [E]/01.flac"},
	} {
		if got := render(one.disambiguation, one.comment, one.advisory); got != one.want {
			t.Errorf("render(%q, %q, %q) = %q, want %q", one.disambiguation, one.comment, one.advisory, got, one.want)
		}
	}
}
