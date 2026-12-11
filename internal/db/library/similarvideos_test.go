package library

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

// mediumBits is the default level's bound, the one the cases below were written against.
var mediumBits = SimilarityMedium.MaxBits()

func hashed(video SimilarVideo, phash uint64) hashedVideo {
	return hashedVideo{video: video, phash: phash}
}

func groupsOf(t *testing.T, videos []hashedVideo, maxBits int) []SimilarGroup {
	t.Helper()
	groups, err := groupSimilar(t.Context(), videos, maxBits, 10)
	if err != nil {
		t.Fatal(err)
	}
	return groups
}

func TestGroupSimilar_JoinsNearHashesAcrossBandsAndLeavesStrangersAlone(t *testing.T) {
	base := uint64(0x0123456789ABCDEF)
	hashes := []uint64{
		base,
		base ^ 0b1011,        // 3 bits off, low band
		base ^ (0b101 << 60), // 2 bits off, high band
		^base,                // far
		0xF0F0F0F0F0F0F0F0,   // far
	}
	videos := make([]hashedVideo, len(hashes))
	for index := range videos {
		videos[index] = hashed(SimilarVideo{MediaObjectID: int64(index + 1), SizeBytes: int64(100 - index)}, hashes[index])
	}
	groups := groupsOf(t, videos, mediumBits)
	want := []SimilarGroup{{MaxDistance: 5, Videos: []SimilarVideo{
		{MediaObjectID: 1, SizeBytes: 100}, {MediaObjectID: 2, SizeBytes: 99}, {MediaObjectID: 3, SizeBytes: 98},
	}}}
	if !reflect.DeepEqual(groups, want) {
		t.Errorf("groups = %+v, want %+v", groups, want)
	}
}

func TestGroupSimilar_NineBitsApartAreNotOneCut(t *testing.T) {
	videos := []hashedVideo{hashed(SimilarVideo{MediaObjectID: 1}, 0), hashed(SimilarVideo{MediaObjectID: 2}, 0x1FF)}
	if groups := groupsOf(t, videos, mediumBits); groups != nil {
		t.Errorf("groups = %+v, want none", groups)
	}
}

func TestGroupSimilar_EpisodesWithTheSameOpeningButOtherLengthsAreNotOneCut(t *testing.T) {
	videos := []hashedVideo{
		hashed(SimilarVideo{MediaObjectID: 1, DurationMs: 2_700_000}, 0),
		hashed(SimilarVideo{MediaObjectID: 2, DurationMs: 2_640_000}, 0b11),
	}
	if groups := groupsOf(t, videos, mediumBits); groups != nil {
		t.Errorf("groups = %+v, want none", groups)
	}
	videos[1].video.DurationMs = 2_690_000
	want := []SimilarGroup{{MaxDistance: 2, Videos: []SimilarVideo{videos[0].video, videos[1].video}}}
	if groups := groupsOf(t, videos, mediumBits); !reflect.DeepEqual(groups, want) {
		t.Errorf("groups = %+v, want %+v", groups, want)
	}
}

func TestGroupSimilar_TheLevelSetsHowFarApartTwoHashesMayBe(t *testing.T) {
	videos := []hashedVideo{hashed(SimilarVideo{MediaObjectID: 1}, 0), hashed(SimilarVideo{MediaObjectID: 2}, 0b1111111111)}
	for _, test := range []struct {
		level SimilarityLevel
		bits  int
		want  bool
	}{
		{SimilarityExact, 0, false}, {SimilarityHigh, 4, false}, {SimilarityMedium, 8, false}, {SimilarityLow, 10, true}, {SimilarityLowest, 14, true},
	} {
		if got := test.level.MaxBits(); got != test.bits {
			t.Errorf("%s: %d bits, want %d", test.level, got, test.bits)
		}
		if got := groupsOf(t, videos, test.level.MaxBits()) != nil; got != test.want {
			t.Errorf("%s: ten bits apart grouped = %v, want %v", test.level, got, test.want)
		}
	}
	same := []hashedVideo{hashed(SimilarVideo{MediaObjectID: 1}, 7), hashed(SimilarVideo{MediaObjectID: 2}, 7)}
	if groups := groupsOf(t, same, SimilarityExact.MaxBits()); len(groups) != 1 || groups[0].MaxDistance != 0 {
		t.Errorf("exact: groups = %+v, want the one identical pair", groups)
	}
}

func TestCollectVideosCountsAFileLinkedAtManyPathsOnce(t *testing.T) {
	row := func(id int64, rel string, root int64) librarydb.ListHashedVideosRow {
		return librarydb.ListHashedVideosRow{ID: id, Phash: sql.NullInt64{Int64: 5, Valid: true}, RootFolderID: root, RelPath: rel}
	}
	rows := []librarydb.ListHashedVideosRow{row(1, "a/one.mkv", 1), row(1, "b/one.mkv", 1), row(2, "c/two.mkv", 1), row(3, "d/other.mkv", 9)}
	got, err := collectVideos(rows, []int64{1})
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	var counts []int
	for _, video := range got {
		paths, counts = append(paths, video.video.RelPath), append(counts, video.video.PathCount)
	}
	if !reflect.DeepEqual(paths, []string{"a/one.mkv", "c/two.mkv"}) || !reflect.DeepEqual(counts, []int{2, 1}) {
		t.Fatalf("videos = %v with path counts %v, want [a/one.mkv c/two.mkv] with [2 1]", paths, counts)
	}
}

func TestMatchesHash_NeedsNearPhashAndSameLength(t *testing.T) {
	base := uint64(0x0123456789ABCDEF)
	cases := []struct {
		name   string
		phash  uint64
		heldMs int64
		want   bool
	}{
		{"same cut re-encoded", base ^ 0b101, 1_500_000, true},
		{"phash too far", ^base, 1_500_000, false},
		{"another length", base, 1_200_000, false},
	}
	for _, c := range cases {
		if got := matchesHash(c.phash, c.heldMs, base, 1_500_000, mediumBits); got != c.want {
			t.Errorf("%s: matched %v, want %v", c.name, got, c.want)
		}
	}
}

func TestPreviewVersionIsTheHashersVersion(t *testing.T) {
	if PreviewVersion != mediatool.PerceptualVersion {
		t.Errorf("PreviewVersion = %d, mediatool.PerceptualVersion = %d", PreviewVersion, mediatool.PerceptualVersion)
	}
}

func syntheticVideos(clusters int) []hashedVideo {
	state := uint64(0x9e3779b97f4a7c15)
	next := func() uint64 {
		state ^= state << 13
		state ^= state >> 7
		state ^= state << 17
		return state
	}
	var videos []hashedVideo
	for cluster := range clusters {
		base := next()
		for member := range 3 {
			hash := base
			for range member * 3 {
				hash ^= 1 << (next() % 64)
			}
			videos = append(videos, hashedVideo{
				video: SimilarVideo{MediaObjectID: int64(len(videos)), DurationMs: int64(1_400_000 + cluster*10_000 + member*100), SizeBytes: int64(len(videos))},
				phash: hash,
			})
		}
	}
	return videos
}

func TestGroupSimilar_FindsEachClusterOnce(t *testing.T) {
	groups, err := groupSimilar(t.Context(), syntheticVideos(700), mediumBits, 10_000)
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 700 {
		t.Fatalf("%d groups, want 700 clusters", len(groups))
	}
	for _, group := range groups {
		if len(group.Videos) != 3 || group.Videos[0].MediaObjectID/3 != group.Videos[1].MediaObjectID/3 || group.Videos[1].MediaObjectID/3 != group.Videos[2].MediaObjectID/3 {
			t.Fatalf("group %+v is not one cluster", group.Videos)
		}
	}
}

func TestGroupSimilar_StopsWhenTheRequestEnds(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := groupSimilar(ctx, syntheticVideos(700), mediumBits, 10); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}
