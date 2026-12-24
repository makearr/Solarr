package music

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

func tracklist(titles ...string) musicbrainz.Release {
	medium := musicbrainz.Medium{Position: 1}
	for i, title := range titles {
		medium.Tracks = append(medium.Tracks, musicbrainz.Track{Position: i + 1, Title: title})
	}
	return musicbrainz.Release{Media: []musicbrainz.Medium{medium}}
}

// A whole album tagged "(Remastered 2011)" against the plain titles still pairs every file.
func TestFitTracklist_QualifiersOfAPressingDoNotBreakThePairing(t *testing.T) {
	var locals []LocalTrack
	var titles []string
	for i := 1; i <= 10; i++ {
		title := fmt.Sprintf("Invented Song %d", i)
		titles = append(titles, title)
		locals = append(locals, LocalTrack{Track: i, Title: Claim{Value: title + " (Remastered 2011)", Provenance: ProvenanceTag}})
	}
	if fit := fitTracklist(locals, tracklist(titles...), false); fit.supported != 10 {
		t.Errorf("supported = %d, want all 10", fit.supported)
	}
}

// A live track is another recording: its file pairs with it, not with the studio take.
func TestFitTracklist_ALiveQualifierStillTellsRecordingsApart(t *testing.T) {
	locals := []LocalTrack{
		{Track: 2, Title: Claim{Value: "Invented Song (Live)", Provenance: ProvenanceTag}},
	}
	fit := fitTracklist(locals, tracklist("Invented Song", "Invented Song (Live)"), false)
	if fit.tracks[0] == nil || fit.tracks[0].Position != 2 {
		t.Errorf("tracks[0] = %+v, want the live track at position 2", fit.tracks[0])
	}
}

func releaseWithPregap(titles ...string) musicbrainz.Release {
	release := tracklist(titles...)
	pregap := musicbrainz.Track{Position: 0, Optional: true, Title: "Hidden Zeta"}
	release.Media[0].Tracks = append([]musicbrainz.Track{pregap}, release.Media[0].Tracks...)
	return release
}

// A pregap no file claims is not a track the folder lacks; one a file is tagged for is placed on it.
func TestFitTracklist_AnUnmappedPregapIsNotAMissingTrack(t *testing.T) {
	locals := []LocalTrack{{Track: 1, Title: Claim{Value: "Invented One", Provenance: ProvenanceTag}}, {Track: 2, Title: Claim{Value: "Invented Two", Provenance: ProvenanceTag}}}
	release := releaseWithPregap("Invented One", "Invented Two")

	fit := fitTracklist(locals, release, false)

	if fit.trackCount != 2 || fit.mapped != 2 || trackCount(release) != 2 {
		t.Errorf("want trackCount 2, mapped 2, trackCount(release) 2; got %d, %d, %d", fit.trackCount, fit.mapped, trackCount(release))
	}
	withHidden := append([]LocalTrack{{Title: Claim{Value: "Hidden Zeta", Provenance: ProvenanceTag}}}, locals...)
	fit = fitTracklist(withHidden, release, false)
	if fit.trackCount != 3 || fit.mapped != 3 || fit.tracks[0] == nil || fit.tracks[0].Position != 0 {
		t.Errorf("want the hidden file on position 0 with trackCount 3, got count %d, mapped %d, %+v", fit.trackCount, fit.mapped, fit.tracks[0])
	}
}

// Continuous numbering across discs counts the tracks owed, never the pregap before them.
func TestFitTracklist_ContinuousNumbersSkipThePregap(t *testing.T) {
	release := releaseWithPregap("Invented One", "Invented Two")
	release.Media = append(release.Media, musicbrainz.Medium{Position: 2, Tracks: []musicbrainz.Track{{Position: 1, Title: "Invented Three"}}})

	fit := fitTracklist([]LocalTrack{{Track: 3}}, release, false)

	if fit.mapped != 1 || len(fit.costs) != 1 || fit.costs[0] != 0 || fit.tracks[0].Disc != 2 {
		t.Errorf("want track 3 placed on disc 2 track 1 at no cost, got mapped %d costs %v", fit.mapped, fit.costs)
	}
}

func TestRefinementFor_APregapBecomesAnOptionalPartAndAddsNoRuntime(t *testing.T) {
	release := releaseWithPregap("Invented One")
	release.Media[0].Tracks[0].DurationMs = 61000
	release.Media[0].Tracks[1].DurationMs = 1000

	_, _, _, refinement, parts := refinementFor(musicbrainz.ReleaseGroup{}, release)

	if len(parts) != 2 || !parts[0].Optional || parts[0].MediaRef != "disc1:track0" || parts[0].SortKey != "00010000" || parts[1].Optional {
		t.Errorf("parts = %+v, want an optional disc1:track0 then a plain track", parts)
	}
	if refinement.RuntimeMs == nil || *refinement.RuntimeMs != 1000 {
		t.Errorf("RuntimeMs = %v, want 1000", refinement.RuntimeMs)
	}
}

// pairedAlbum is one album of one release with two tracks.
type pairedAlbum struct{ namedAlbumLookup }

// Album answers no release when none is named, as MusicBrainz does.
func (pairedAlbum) Album(_ context.Context, _ musicbrainz.Priority, rg, release string) (musicbrainz.ReleaseGroup, musicbrainz.Release, error) {
	group := musicbrainz.ReleaseGroup{MBID: rg, Title: "Tora Vakor", ArtistCredit: []musicbrainz.ArtistCredit{{Name: "Nebo"}}}
	if release == "" {
		return group, musicbrainz.Release{}, nil
	}
	return group, pairedRelease(), nil
}

func (pairedAlbum) Releases(context.Context, musicbrainz.Priority, string) ([]musicbrainz.Release, error) {
	return []musicbrainz.Release{{MBID: "rel-0"}, pairedRelease()}, nil
}

func pairedRelease() musicbrainz.Release {
	return musicbrainz.Release{MBID: "rel-1", Date: "2004-03-01", Media: []musicbrainz.Medium{{Position: 1, Tracks: []musicbrainz.Track{
		{Position: 1, Title: "Katupo", DurationMs: 100000, RecordingMBID: "rec-1"}, {Position: 2, Title: "Binip", DurationMs: 200000},
	}}}}
}

type pairingTool struct{ mediatool.Tool }

func (pairingTool) ReadTags(_ context.Context, paths []string) ([]mediatool.Probe, error) {
	probes := make([]mediatool.Probe, len(paths))
	for index := range probes {
		probes[index].Measured = mediatool.Measured{AudioCodec: "flac", Duration: time.Duration(index+1) * 100 * time.Second, AudioBitrate: 900000}
	}
	return probes, nil
}

func pairingRequest(pairs ...batch.Pair) batch.HeldRequest {
	unit := inspect.Unit{Media: []inspect.File{{RelPath: "a/x.flac"}, {RelPath: "a/y.flac"}, {RelPath: "a/z.flac"}}}
	return batch.HeldRequest{Unit: unit, As: &batch.Named{Provider: ProviderReleaseGroup, ExternalID: "rg-1"}, ReleaseID: "rel-1", Pairs: pairs}
}

func TestPairedPlacement_PlacesOnlyThePairedFilesAsTheTracksNamed(t *testing.T) {
	importer := Importer{config: ImporterConfig{Albums: pairedAlbum{}}, logger: slog.Default()}
	placement, request, err := importer.pairedPlacement(t.Context(), pairingRequest(batch.Pair{RelPath: "a/z.flac", Disc: 1, Track: 1}, batch.Pair{RelPath: "a/x.flac", Disc: 1, Track: 2}))
	if err != nil {
		t.Fatal(err)
	}
	year := int64(2004)
	want := &AlbumPlacement{ReleaseMBID: "rel-1", AlbumTitle: "Tora Vakor", ArtistName: "Nebo", ReleaseYear: &year, DiscCount: 1, Tracks: map[string]ReleaseTrack{
		"a/z.flac": {Disc: 1, Position: 1, Title: "Katupo", RecordingMBID: "rec-1"}, "a/x.flac": {Disc: 1, Position: 2, Title: "Binip"},
	}}
	if !reflect.DeepEqual(placement, want) {
		t.Errorf("placement = %+v, want %+v", placement, want)
	}
	if want := []inspect.File{{RelPath: "a/z.flac"}, {RelPath: "a/x.flac"}}; !reflect.DeepEqual(request.Unit.Media, want) {
		t.Errorf("files placed = %+v, want %+v", request.Unit.Media, want)
	}
}

func TestPairedPlacement_RefusesWhatTheReleaseDoesNotBear(t *testing.T) {
	importer := Importer{config: ImporterConfig{Albums: pairedAlbum{}}, logger: slog.Default()}
	one := batch.Pair{RelPath: "a/x.flac", Disc: 1, Track: 1}
	otherRelease := pairingRequest(one)
	otherRelease.ReleaseID = "rel-2"
	for name, request := range map[string]batch.HeldRequest{
		"a track not on it":  pairingRequest(batch.Pair{RelPath: "a/x.flac", Disc: 1, Track: 3}),
		"one track twice":    pairingRequest(one, batch.Pair{RelPath: "a/y.flac", Disc: 1, Track: 1}),
		"one file twice":     pairingRequest(one, batch.Pair{RelPath: "a/x.flac", Disc: 1, Track: 2}),
		"a file not in unit": pairingRequest(batch.Pair{RelPath: "a/w.flac", Disc: 1, Track: 1}),
		"another release":    otherRelease,
	} {
		if _, _, err := importer.pairedPlacement(t.Context(), request); !errors.Is(err, batch.ErrPairNotOnRelease) {
			t.Errorf("%s: %v, want the pairing refused", name, err)
		}
	}
}

// Files that match some other album still get the tracks of the album named, whether or not its release is known.
func TestPairing_ShowsTheFilesMeasuredBesideTheReleasesTracks(t *testing.T) {
	importer := Importer{config: ImporterConfig{Albums: pairedAlbum{}, Tool: pairingTool{}}, logger: slog.Default()}
	for _, release := range []string{"", "rel-1"} {
		request := pairingRequest()
		request.Unit.Media, request.ReleaseID = request.Unit.Media[:2], release
		pairing, err := importer.Pairing(t.Context(), request, false)
		if err != nil {
			t.Fatalf("release %q: %v", release, err)
		}
		if pairing.ReleaseID != "rel-1" || pairing.Artist != "Nebo" || pairing.As != *request.As {
			t.Errorf("release %q: pairing of %+v: release %q by %q", release, pairing.As, pairing.ReleaseID, pairing.Artist)
		}
		if want := []batch.PairTrack{{Disc: 1, Position: 1, Title: "Katupo", DurationMs: 100000}, {Disc: 1, Position: 2, Title: "Binip", DurationMs: 200000}}; !reflect.DeepEqual(pairing.Tracks, want) {
			t.Errorf("release %q: tracks = %+v", release, pairing.Tracks)
		}
		if len(pairing.Files) != 2 || pairing.Files[1].DurationMs != 200000 || pairing.Files[1].Codec != "flac" || pairing.Files[1].BitrateKbps != 900 || pairing.Files[1].Title != "y.flac" {
			t.Errorf("release %q: files = %+v", release, pairing.Files)
		}
	}
}

func TestPlacement_KeepsWhichFilesWereTaken(t *testing.T) {
	got := Importer{}.placement(1, Placed{WorkID: 2, SourceRels: []string{"a/01.flac"}})
	if !slices.Equal(got.SourceRels, []string{"a/01.flac"}) {
		t.Errorf("SourceRels = %v", got.SourceRels)
	}
}
