package library

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math/bits"
	"path"
	"slices"
	"strings"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// PreviewVersion is the algorithm the preview pictures come from (mediatool.PerceptualVersion); a video previewed by
// another version is previewed again.
const PreviewVersion = 3

// SimilarVideos finds videos that look like one another by their Stash phash: the same cut in another encode, size or
// container. It only reads.
type SimilarVideos struct {
	store *store.Store
}

// NewSimilarVideos builds it over an open library store.
func NewSimilarVideos(opened *store.Store) SimilarVideos { return SimilarVideos{store: opened} }

// SimilarVideo is one hashed file.
type SimilarVideo struct {
	MediaObjectID int64
	SizeBytes     int64
	// DurationMs is zero when unprobed; the duration gate then lets the pair through.
	DurationMs   int64
	Width        int64
	Height       int64
	RootFolderID int64
	RelPath      string
	// PathCount is how many paths hold this file; RelPath is the first of them.
	PathCount int
	// Phash is the video's Stash phash; two videos are that many bits apart as their hashes differ.
	Phash uint64
	// File is what the probe measured; WorkID is zero for a file no work owns.
	File      PartFile
	WorkID    int64
	WorkTitle string
}

// SimilarGroup is files whose hashes chain together within the distance; the largest comes first.
type SimilarGroup struct {
	// MaxDistance is the widest gap between the phashes of two neighbours that joined the group, in bits.
	MaxDistance int
	Videos      []SimilarVideo
}

// SimilarityLevel is how far apart two videos' hashes may be and still count as one video, named as Stash names them.
type SimilarityLevel string

// The levels; Medium is what the finder used before the level was a choice.
const (
	SimilarityExact  SimilarityLevel = "exact"
	SimilarityHigh   SimilarityLevel = "high"
	SimilarityMedium SimilarityLevel = "medium"
	SimilarityLow    SimilarityLevel = "low"
	// SimilarityLowest was found free of false positives at 10 bits, so it reaches further.
	SimilarityLowest SimilarityLevel = "lowest"
)

// MaxBits is the Hamming distance between phashes at or under which two videos of one length are the same video; an
// unknown level is Medium.
func (l SimilarityLevel) MaxBits() int {
	switch l {
	case SimilarityExact:
		return 0
	case SimilarityHigh:
		return 4
	case SimilarityLow:
		return 10
	case SimilarityLowest:
		return 14
	}
	return 8
}

// hashedVideo is one video with what it is compared by.
type hashedVideo struct {
	video SimilarVideo
	phash uint64
}

// sameLength is whether two durations can be one cut: episodes sharing an opening differ by far more than an encode does.
func sameLength(first, second int64) bool {
	if first == 0 || second == 0 {
		return true
	}
	return max(first, second)-min(first, second) <= max(5_000, max(first, second)/50)
}

// Groups answers the groups of similar videos among those with a path in rootFolderIDs, most files first.
func (s SimilarVideos) Groups(ctx context.Context, rootFolderIDs []int64, level SimilarityLevel, limit int) ([]SimilarGroup, error) {
	groups, err := s.compare(ctx, rootFolderIDs, level, limit)
	if err != nil {
		return nil, err
	}
	if err := s.addFacts(ctx, groups); err != nil {
		return nil, err
	}
	return groups, nil
}

// compare groups the hashed videos on the roots without reading their facts.
func (s SimilarVideos) compare(ctx context.Context, rootFolderIDs []int64, level SimilarityLevel, limit int) ([]SimilarGroup, error) {
	rows, err := librarydb.New(s.store.Read()).ListHashedVideos(ctx)
	if err != nil {
		return nil, fmt.Errorf("library: list hashed videos: %w", err)
	}
	videos, err := collectVideos(rows, rootFolderIDs)
	if err != nil {
		return nil, err
	}
	return groupSimilar(ctx, videos, level.MaxBits(), limit)
}

// factsChunk is how many videos' facts one query reads.
const factsChunk = 200

// addFacts reads what the probe measured of each video that made a group, and the work it belongs to, a chunk of videos per query.
func (s SimilarVideos) addFacts(ctx context.Context, groups []SimilarGroup) error {
	queries := librarydb.New(s.store.Read())
	var ids []int64
	for _, group := range groups {
		for _, video := range group.Videos {
			ids = append(ids, video.MediaObjectID)
		}
	}
	facts := make(map[int64]librarydb.ListVideoFactsRow, len(ids))
	for start := 0; start < len(ids); start += factsChunk {
		encoded, err := json.Marshal(ids[start:min(start+factsChunk, len(ids))])
		if err != nil {
			return fmt.Errorf("library: encode video ids: %w", err)
		}
		rows, err := queries.ListVideoFacts(ctx, string(encoded))
		if err != nil {
			return fmt.Errorf("library: video facts: %w", err)
		}
		for _, row := range rows {
			facts[row.ID] = row
		}
	}
	for _, group := range groups {
		for index := range group.Videos {
			video := &group.Videos[index]
			row, found := facts[video.MediaObjectID]
			if !found {
				return fmt.Errorf("library: video %d facts: %w", video.MediaObjectID, sql.ErrNoRows)
			}
			video.WorkID, video.WorkTitle = row.WorkID, row.WorkTitle
			video.File = PartFile{
				MediaObjectID: row.ID, AudioCodec: row.AudioCodec.String, VideoCodec: row.VideoCodec.String, Container: row.Container.String,
				BitrateKbps: bitrateKbps(row.OverallBitrate, row.AudioBitrate, true), Lossless: row.Lossless.Valid && row.Lossless.Int64 == 1,
				Extension: strings.ToLower(strings.TrimPrefix(path.Ext(video.RelPath), ".")), RelPath: video.RelPath, SizeBytes: row.SizeBytes,
				Resolution: row.Resolution.String, HDR: row.Hdr.String, AudioChannels: row.AudioChannels.String,
				VideoBitrateKbps: row.VideoBitrate.Int64 / 1000, AudioLanguages: jsonStrings(row.Languages), Subtitles: jsonStrings(row.Subtitles),
				FrameRate: row.FrameRate.Float64, CRF: row.Crf.Float64, HeightPx: row.Height.Int64, DurationMs: row.DurationMs.Int64,
			}
		}
	}
	return nil
}

// MatchInWork answers the videos of one work that show the same pictures as the given phash, by the finder's own test
// at level: the import's way to tell a download is a file the work already holds.
func (s SimilarVideos) MatchInWork(ctx context.Context, workID int64, phash uint64, durationMs int64, level SimilarityLevel) ([]int64, error) {
	same, err := s.WorkMatcher(ctx, workID, level)
	if err != nil {
		return nil, err
	}
	return same(phash, durationMs), nil
}

// WorkMatcher reads a work's hashed videos once and answers, for each phash, the ones that show the same pictures.
func (s SimilarVideos) WorkMatcher(ctx context.Context, workID int64, level SimilarityLevel) (func(phash uint64, durationMs int64) []int64, error) {
	rows, err := librarydb.New(s.store.Read()).ListWorkVideoHashes(ctx, workID)
	if err != nil {
		return nil, fmt.Errorf("library: list hashed videos of work %d: %w", workID, err)
	}
	return func(phash uint64, durationMs int64) []int64 {
		var matches []int64
		for _, row := range rows {
			if matchesHash(uint64(row.Phash.Int64), row.DurationMs.Int64, phash, durationMs, level.MaxBits()) {
				matches = append(matches, row.ID)
			}
		}
		return matches
	}, nil
}

func matchesHash(held uint64, heldMs int64, phash uint64, durationMs int64, maxBits int) bool {
	return bits.OnesCount64(held^phash) <= maxBits && sameLength(heldMs, durationMs)
}

// collectVideos keeps the hashed videos on the given roots, a file linked at several paths once.
func collectVideos(rows []librarydb.ListHashedVideosRow, rootFolderIDs []int64) ([]hashedVideo, error) {
	inRoots := make(map[int64]bool, len(rootFolderIDs))
	for _, id := range rootFolderIDs {
		inRoots[id] = true
	}
	var videos []hashedVideo
	position := map[int64]int{}
	for _, row := range rows {
		if !inRoots[row.RootFolderID] || !row.Phash.Valid {
			continue
		}
		// One file linked at many paths is one video, not a group of copies.
		if at, seen := position[row.ID]; seen {
			videos[at].video.PathCount++
			continue
		}
		position[row.ID] = len(videos)
		videos = append(videos, hashedVideo{
			video: SimilarVideo{MediaObjectID: row.ID, SizeBytes: row.SizeBytes, DurationMs: row.DurationMs.Int64, Width: row.Width.Int64, Height: row.Height.Int64, RootFolderID: row.RootFolderID, RelPath: row.RelPath, PathCount: 1, Phash: uint64(row.Phash.Int64)},
			phash: uint64(row.Phash.Int64),
		})
	}
	return videos, nil
}

// bucketsPerCheck is how many band buckets are compared between looks at ctx.
const bucketsPerCheck = 1000

// groupSimilar joins videos whose phashes are within maxBits and whose lengths agree into groups of two or more, and
// stops when ctx ends.
func groupSimilar(ctx context.Context, videos []hashedVideo, maxBits, limit int) ([]SimilarGroup, error) {
	parent := make([]int, len(videos))
	for index := range parent {
		parent[index] = index
	}
	find := func(index int) int {
		for parent[index] != index {
			parent[index] = parent[parent[index]]
			index = parent[index]
		}
		return index
	}
	widest := make(map[int]int)
	err := eachSimilarPair(ctx, videos, maxBits, func(first, second, distance int) {
		rootFirst, rootSecond := find(first), find(second)
		if rootFirst != rootSecond {
			parent[rootSecond] = rootFirst
			widest[rootFirst] = max(widest[rootFirst], widest[rootSecond])
		}
		widest[rootFirst] = max(widest[rootFirst], distance)
	})
	if err != nil {
		return nil, err
	}
	byRoot := make(map[int][]SimilarVideo)
	for index, video := range videos {
		byRoot[find(index)] = append(byRoot[find(index)], video.video)
	}
	var groups []SimilarGroup
	for root, members := range byRoot {
		if len(members) > 1 {
			slices.SortFunc(members, func(a, b SimilarVideo) int {
				return cmp.Or(cmp.Compare(b.SizeBytes, a.SizeBytes), cmp.Compare(a.MediaObjectID, b.MediaObjectID))
			})
			groups = append(groups, SimilarGroup{MaxDistance: widest[root], Videos: members})
		}
	}
	slices.SortFunc(groups, func(a, b SimilarGroup) int {
		if len(a.Videos) != len(b.Videos) {
			return len(b.Videos) - len(a.Videos)
		}
		return cmp.Or(cmp.Compare(b.Videos[0].SizeBytes, a.Videos[0].SizeBytes), cmp.Compare(a.Videos[0].MediaObjectID, b.Videos[0].MediaObjectID))
	})
	if len(groups) > limit {
		groups = groups[:limit]
	}
	return groups, nil
}

// firstSharedBand is the lowest of the bands the xor of two phashes is zero in: the band that finds the pair first.
func firstSharedBand(xor uint64, bands int) int {
	for band := range bands {
		low, high := band*64/bands, (band+1)*64/bands
		if xor>>low&(uint64(1)<<(high-low)-1) == 0 {
			return band
		}
	}
	return bands
}

// eachSimilarPair visits once every pair within maxBits whose lengths agree: such hashes share one of maxBits+1 bands, so
// only a band's bucket is compared, in the first band shared, ordered by length to skip pairs too long for each other.
func eachSimilarPair(ctx context.Context, videos []hashedVideo, maxBits int, visit func(first, second, distance int)) error {
	bands := maxBits + 1
	compare := func(first, second, band int) {
		distance := bits.OnesCount64(videos[first].phash ^ videos[second].phash)
		if distance > maxBits || firstSharedBand(videos[first].phash^videos[second].phash, bands) != band ||
			!sameLength(videos[first].video.DurationMs, videos[second].video.DurationMs) {
			return
		}
		visit(first, second, distance)
	}
	checked := 0
	for band := range bands {
		low, high := band*64/bands, (band+1)*64/bands
		mask := uint64(1)<<(high-low) - 1
		buckets := make(map[uint64][]int)
		for index, video := range videos {
			key := video.phash >> low & mask
			buckets[key] = append(buckets[key], index)
		}
		for _, members := range buckets {
			if checked++; checked%bucketsPerCheck == 0 {
				if err := ctx.Err(); err != nil {
					return err
				}
			}
			// Unknown lengths (0) are comparable with everything; the rest are ordered, and a longer one that is too
			// long for this one is too long for all that follow.
			var unknown, known []int
			for _, member := range members {
				if videos[member].video.DurationMs == 0 {
					unknown = append(unknown, member)
				} else {
					known = append(known, member)
				}
			}
			slices.SortFunc(known, func(a, b int) int { return cmp.Compare(videos[a].video.DurationMs, videos[b].video.DurationMs) })
			for i, first := range known {
				for _, second := range known[i+1:] {
					if !sameLength(videos[first].video.DurationMs, videos[second].video.DurationMs) {
						break
					}
					compare(first, second, band)
				}
			}
			for i, first := range unknown {
				for _, second := range unknown[i+1:] {
					compare(first, second, band)
				}
				for _, second := range known {
					compare(first, second, band)
				}
			}
		}
	}
	return nil
}
