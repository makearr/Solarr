package music_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/journal/journaltest"
	"github.com/makearr/Solarr/internal/media/music"
	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

// foundAlbum is oneAlbum for an import that searches for it.
type foundAlbum struct{ oneAlbum }

func (a foundAlbum) Search(ctx context.Context, priority musicbrainz.Priority, _, _ string, _ int) ([]musicbrainz.ReleaseGroupMatch, error) {
	group, _, err := a.Album(ctx, priority, "", "")
	return []musicbrainz.ReleaseGroupMatch{{ReleaseGroup: group, ArtistCredit: "Mirela Tovan", ArtistNames: "Mirela Tovan"}}, err
}

// taggedAlbum reads oneAlbum's tags from its files.
type taggedAlbum struct{ mediatool.Tool }

func (taggedAlbum) ReadTags(_ context.Context, paths []string) ([]mediatool.Probe, error) {
	probes := make([]mediatool.Probe, len(paths))
	for i, file := range paths {
		title, number, duration := "Glass Meridian", "1", 200*time.Second
		if strings.Contains(file, "02") {
			title, number, duration = "Salt Index", "2", 300*time.Second
		}
		probes[i] = mediatool.Probe{
			Path: file, Measured: mediatool.Measured{AudioCodec: "flac", Duration: duration},
			Tags: mediatool.Tags{
				"title": title, "tracknumber": number, "album": "Quiet Meridian", "albumartist": "Mirela Tovan",
				"musicbrainz_releasegroupid": "11111111-2222-4333-8444-555555555555",
			},
		}
	}
	return probes, nil
}

func stoppedMusic(tool mediatool.Tool) func(testing.TB, journaltest.World) batch.Importer {
	return func(_ testing.TB, world journaltest.World) batch.Importer {
		desired, people := library.NewDesired(world.Store), library.NewPeople(world.Store)
		return music.NewImporter(music.ImporterConfig{Tool: tool, Albums: foundAlbum{}, Videos: namedVideo, Committer: music.NewCommitter(music.CommitterConfig{
			FS: world.FS, Roots: journaltest.Roots{}, Affinity: journaltest.Affinity{}, Physical: library.NewPhysical(world.Store),
			Identity: library.NewIdentity(world.Store), Desired: &desired, People: &people, Clock: world.Clock, DefaultProfileID: 42,
			Categories: fakeCategories{journaltest.CategoryID: {
				ID: journaltest.CategoryID, MediaType: "music", MonitorDiscovered: settings.MonitorDiscoveredMonitored, MusicVideos: true,
			}},
			TransferLadder: world.Ladder, ExtraFiles: func(int64) []string { return []string{"cue"} },
		})})
	}
}

// An album stopped at any step of its import is placed, and reverted, like one never stopped.
func TestImport_AnAlbumStoppedWhilePlacing(t *testing.T) {
	journaltest.Run(t, journaltest.Pipeline{
		MediaType: "music", Folder: "Quiet Meridian", Placed: 3, Importer: stoppedMusic(taggedAlbum{}),
		Files: map[string]string{"01.flac": "the first", "02.flac": "the second", "album.cue": "the sheet"},
	})
}

var namedVideo = fakeVideoLookup{recordings: []musicbrainz.RecordingMatch{{
	RecordingMBID: "rec-salt", Title: "Salt Index", ArtistCredit: "Mirela Tovan",
	ReleaseGroups: []musicbrainz.ReleaseGroup{{MBID: "rg-meridian", Title: "Quiet Meridian", FirstReleaseDate: "2015-01-01"}},
}}}

// clip is a music video's measurements without a tag.
type clip struct{ mediatool.Tool }

func (clip) ReadTags(_ context.Context, paths []string) ([]mediatool.Probe, error) {
	probes := make([]mediatool.Probe, len(paths))
	for i, file := range paths {
		probes[i] = mediatool.Probe{Path: file, Measured: mediatool.Measured{Duration: 4 * time.Minute, VideoCodec: "h264", AudioCodec: "aac"}}
	}
	return probes, nil
}

// A music video stopped at any step of its import is placed, and reverted, like one never stopped.
func TestImport_AMusicVideoStoppedWhilePlacing(t *testing.T) {
	journaltest.Run(t, journaltest.Pipeline{
		MediaType: "music", Folder: "Mirela Tovan - Salt Index (2015)", Placed: 1, Importer: stoppedMusic(clip{}),
		Named: batch.Named{Provider: music.ProviderVideoRecording, ExternalID: "rec-salt"},
		Files: map[string]string{"Mirela Tovan - Salt Index (2015).mkv": "the video"},
	})
}
