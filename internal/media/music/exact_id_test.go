package music

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
	"github.com/makearr/Solarr/internal/platform/httpx"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

type idLookup struct {
	AlbumLookup
	isrcs   map[string][]string
	upc     map[string][]string
	links   map[string][2]string
	noKey   bool
	err     error
	told    []error
	lookups []string
}

func idGroup(id string) musicbrainz.ReleaseGroup {
	kind := "Album"
	if id == "single" {
		kind = "Single"
	}
	return musicbrainz.ReleaseGroup{MBID: id, PrimaryType: kind, ArtistCredit: []musicbrainz.ArtistCredit{{Name: "Vakor"}}}
}

func (l *idLookup) ISRC(_ context.Context, _ musicbrainz.Priority, isrc string) ([]musicbrainz.RecordingMatch, error) {
	l.lookups = append(l.lookups, isrc)
	if l.err != nil {
		return nil, l.err
	}
	var recording musicbrainz.RecordingMatch
	for _, id := range l.isrcs[isrc] {
		recording.ReleaseGroups = append(recording.ReleaseGroups, idGroup(id))
	}
	return []musicbrainz.RecordingMatch{recording}, nil
}

func (l *idLookup) SearchReleases(_ context.Context, _ musicbrainz.Priority, query musicbrainz.ReleaseQuery, _ int) ([]musicbrainz.ReleaseGroupMatch, error) {
	var matches []musicbrainz.ReleaseGroupMatch
	for _, id := range l.upc[query.Barcode] {
		matches = append(matches, musicbrainz.ReleaseGroupMatch{ReleaseGroup: idGroup(id), ArtistCredit: "Vakor"})
	}
	return matches, nil
}

func (l *idLookup) ExactIDFailed(_ context.Context, err error) { l.told = append(l.told, err) }

func (l *idLookup) Configured() bool { return !l.noKey }

func (l *idLookup) SpotifyTrack(_ context.Context, id string) (string, string, error) {
	return l.links[id][0], l.links[id][1], nil
}

func recalledIDs(groups []recalled) []string {
	var ids []string
	for _, group := range groups {
		ids = append(ids, group.group.MBID)
	}
	return ids
}

func withISRCs(codes ...string) []LocalTrack {
	locals := make([]LocalTrack, len(codes))
	for i, code := range codes {
		locals[i].ISRC = code
	}
	return locals
}

func TestExactIDRecall(t *testing.T) {
	lookup := &idLookup{isrcs: map[string][]string{
		"A": {"album", "single"}, "B": {"album"}, "C": {"album"}, "D": {"album"}, "E": {"album"}, "F": {"album"},
		"X": {"one"}, "Y": {"two"}, "Z": {"three"},
	}}
	for _, test := range []struct {
		name  string
		codes []string
		want  []string
	}{
		{"the album beats a single holding one of its codes", []string{"A", "B", "C"}, []string{"album"}},
		{"a lone file recalls every group of its code, albums first", []string{"A"}, []string{"album", "single"}},
		{"no group holds the share", []string{"X", "Y", "Z"}, nil},
		{"two of three is the share", []string{"B", "C", "X"}, []string{"album"}},
		{"nothing carries a code", []string{"", ""}, nil},
	} {
		if got := recalledIDs(exactIDRecall(t.Context(), lookup, musicbrainz.PriorityIdentify, withISRCs(test.codes...))); !slices.Equal(got, test.want) {
			t.Errorf("%s: recalled %v, want %v", test.name, got, test.want)
		}
	}
	lookup.lookups = nil
	exactIDRecall(t.Context(), lookup, musicbrainz.PriorityIdentify, withISRCs("A", "B", "C", "D", "E", "F"))
	if want := []string{"A", "B", "C", "D", "E"}; !slices.Equal(lookup.lookups, want) {
		t.Errorf("asked %v, want %v", lookup.lookups, want)
	}
}

func TestExactIDRecall_SpotifyLinks(t *testing.T) {
	lookup := &idLookup{
		links: map[string][2]string{"track1": {"AABBB2400001", "0123456789012"}},
		upc:   map[string][]string{"0123456789012": {"by-barcode"}},
		isrcs: map[string][]string{"AABBB2400001": {"by-isrc"}},
	}
	local := []LocalTrack{{SpotifyTrack: "track1"}}

	got := recalledIDs(exactIDRecall(t.Context(), lookup, musicbrainz.PriorityIdentify, local))
	if want := []string{"by-barcode", "by-isrc"}; !slices.Equal(got, want) {
		t.Errorf("recalled %v, want %v", got, want)
	}
	lookup.noKey = true
	if got := exactIDRecall(t.Context(), lookup, musicbrainz.PriorityIdentify, local); got != nil {
		t.Errorf("without a credential: %v, want nothing", recalledIDs(got))
	}
}

func TestExactIDRecall_TellsAFailureOncePerFolder(t *testing.T) {
	broken := &httpx.StatusError{Status: http.StatusBadRequest}
	for _, test := range []struct {
		name string
		err  error
		told int
	}{
		{"a request the source refuses", broken, 1},
		{"an unknown code", musicbrainz.ErrNotFound, 0},
		{"no source to ask", musicbrainz.ErrNoCapableSource, 0},
		{"a cancelled import", context.Canceled, 0},
		{"a missing page", &httpx.StatusError{Status: http.StatusNotFound}, 0},
	} {
		lookup := &idLookup{err: fmt.Errorf("lookup: %w", test.err)}
		exactIDRecall(t.Context(), lookup, musicbrainz.PriorityIdentify, withISRCs("A", "B", "C"))
		if len(lookup.told) != test.told {
			t.Errorf("%s: told %v, want %d", test.name, lookup.told, test.told)
		}
	}
}

func TestReadLocalTrack_ExactIDs(t *testing.T) {
	local := ReadLocalTrack(mediatool.Tags{
		"ISRC": "aa-bbb-24-00001; CCDDD2400002", "comment": "from https://open.spotify.com/intl-de/track/4aBcD1234567 today",
	}, mediatool.Measured{}, "a/01.flac")
	if local.ISRC != "AABBB2400001" || local.SpotifyTrack != "4aBcD1234567" {
		t.Errorf("ISRC %q, link %q", local.ISRC, local.SpotifyTrack)
	}
	if got := isrcCode("not a code"); got != "" {
		t.Errorf("isrcCode = %q, want none", got)
	}
}

// A folder whose album tags say nothing is recalled by its codes and settled by its tracklist.
func TestIdentifyAlbum_RecalledByISRC(t *testing.T) {
	release := tracklist("Vakor One", "Vakor Two", "Vakor Three")
	release.MBID = "rel"
	lookup := &isrcAlbums{idLookup: &idLookup{isrcs: map[string][]string{"AABBB2400001": {"album"}}}, releases: []musicbrainz.Release{release}}
	var locals []LocalTrack
	for i, title := range []string{"Vakor One", "Vakor Two", "Vakor Three"} {
		locals = append(locals, LocalTrack{Track: i + 1, Title: Claim{Value: title, Provenance: ProvenanceTag}, ISRC: "AABBB2400001"})
	}

	decision, err := IdentifyAlbum(t.Context(), lookup, musicbrainz.PriorityIdentify, locals, Seeds{})

	if err != nil || decision.Outcome != AlbumIdentified || decision.Best.Candidate.ReleaseGroup.MBID != "album" || decision.Best.Candidate.Recall != RecallExactID {
		t.Errorf("decision = %+v, %v", decision, err)
	}
}

type isrcAlbums struct {
	*idLookup
	releases []musicbrainz.Release
}

func (l *isrcAlbums) Releases(context.Context, musicbrainz.Priority, string) ([]musicbrainz.Release, error) {
	return l.releases, nil
}

func (l *isrcAlbums) Search(context.Context, musicbrainz.Priority, string, string, int) ([]musicbrainz.ReleaseGroupMatch, error) {
	return nil, nil
}

func (l *isrcAlbums) SearchRecordings(context.Context, musicbrainz.Priority, string, string, int) ([]musicbrainz.RecordingMatch, error) {
	return nil, nil
}
