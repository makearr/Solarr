package music_test

import (
	"context"
	"errors"
	"log/slog"
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/media/music"
	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

type creditedReleases struct {
	works []musicbrainz.RecordingWork
	asked []string
	err   error
}

func (c *creditedReleases) ReleaseCredits(_ context.Context, priority musicbrainz.Priority, release string) (musicbrainz.Making, error) {
	c.asked = append(c.asked, release)
	if priority != musicbrainz.PriorityBackfill {
		return musicbrainz.Making{}, errors.New("asked ahead of identification")
	}
	return musicbrainz.Making{Works: c.works, Credits: []musicbrainz.Credit{
		{Role: musicbrainz.RoleProducer, Name: "Pia Rowe", ArtistID: "p1"},
		{Recording: "other-recording", Role: musicbrainz.RoleComposer, Name: "Not This", ArtistID: "x"},
		{Role: musicbrainz.RoleProducer, Name: "Max Ode", ArtistID: "m1"},
		{Role: musicbrainz.RoleMixer, Name: "No Id"},
	}}, c.err
}

func TestRecordingCredits_AreAskedOnceForNavidromeLibrariesAndWrittenIntoTheFiles(t *testing.T) {
	fixture := newTagWritebackJob(t, music.TagRoot{ID: 1, Path: "/music", Options: music.TagOptions{WriteIDs: true}})
	identifyFile(t, fixture.opened, "Heka/Zanuvode/01.m4a", "rg-1", "rel-1")
	source := &creditedReleases{}
	job := music.RecordingCreditsJob{
		Credits: library.NewRecordingCredits(fixture.opened), Source: source, Logger: slog.New(slog.DiscardHandler),
		Roots: func(context.Context) ([]music.TagRoot, error) { return fixture.roots, nil },
	}
	run := func() {
		t.Helper()
		if err := job.Run(t.Context(), jobs.Job{}); err != nil {
			t.Fatal(err)
		}
	}
	run()
	if len(source.asked) != 0 {
		t.Fatalf("asked %v for a library without the Navidrome profile", source.asked)
	}
	fixture.roots[0].Options = music.TagOptions{Navidrome: true}
	// A source that is down leaves the release to be asked again.
	source.err = errors.New("down")
	run()
	source.err = nil
	run()
	run()
	if !reflect.DeepEqual(source.asked, []string{"rel-1", "rel-1", "rel-1"}[:2]) {
		t.Fatalf("asked %v, want the failed try and one answered", source.asked)
	}
	edits := fixture.run(t)
	if len(edits) != 1 {
		t.Fatalf("edits = %v", edits)
	}
	separator := mediatool.ListSeparator
	want := mediatool.Tags{"producer": "Pia Rowe" + separator + "Max Ode", "musicbrainz_producerid": "p1" + separator + "m1", "mixer": "No Id"}
	if !reflect.DeepEqual(edits[0].Fill, want) {
		t.Errorf("fill = %v\nwant %v", edits[0].Fill, want)
	}
}
