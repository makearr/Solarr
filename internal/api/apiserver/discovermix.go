package apiserver

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strconv"
	"strings"
)

// maxMixWeight bounds how many turns in one round a library can have.
const maxMixWeight = 5

// mixPosition is how far one library was read into the mixed feed.
type mixPosition struct {
	Rank float64 `json:"p,omitempty"`
	ID   int64   `json:"i,omitempty"`
	Done bool    `json:"d,omitempty"`
}

// mixCursor continues the feed of every library: whose turn is next and where each one stands.
type mixCursor struct {
	Turn      int                   `json:"t"`
	Libraries map[int64]mixPosition `json:"l"`
}

func encodeMixCursor(cursor mixCursor) string {
	raw, _ := json.Marshal(cursor)
	return base64.RawURLEncoding.EncodeToString(raw)
}

func decodeMixCursor(text string) (mixCursor, bool) {
	raw, err := base64.RawURLEncoding.DecodeString(text)
	if err != nil {
		return mixCursor{}, false
	}
	var cursor mixCursor
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.DisallowUnknownFields()
	return cursor, decoder.Decode(&cursor) == nil && cursor.Turn >= 0 && cursor.Libraries != nil
}

// parseMixWeights reads "library:turns" pairs; a library not named has one turn, none leaves it out.
func parseMixWeights(pairs []string) (map[int64]int, bool) {
	weights := map[int64]int{}
	for _, pair := range pairs {
		library, turns, found := strings.Cut(pair, ":")
		id, idErr := strconv.ParseInt(library, 10, 64)
		weight, weightErr := strconv.Atoi(turns)
		if !found || idErr != nil || weightErr != nil || weight < 0 || weight > maxMixWeight {
			return nil, false
		}
		weights[id] = weight
	}
	return weights, true
}

// mixTurns is one round: every library once, then once more those weighted higher, so no library bunches up.
func mixTurns(categories []int64, weights map[int64]int) []int64 {
	turns := []int64{}
	for round := range maxMixWeight {
		for _, id := range categories {
			weight, named := weights[id]
			if !named {
				weight = 1
			}
			if round < weight {
				turns = append(turns, id)
			}
		}
	}
	return turns
}

// mixedRecommendations answers up to limit items taken from the libraries in turn, each one's own ranking kept, and
// where to go on; nil once no library has more.
func (s *Server) mixedRecommendations(ctx context.Context, age *ViewerAge, query DiscoverQuery, categories []int64,
	weights map[int64]int, from mixCursor, limit int64) ([]DiscoverItem, *mixCursor, error) {
	turns := mixTurns(categories, weights)
	if len(turns) == 0 {
		return nil, nil, nil
	}
	lists, resumes := map[int64][]DiscoverItem{}, map[int64]*DiscoverItem{}
	for _, id := range turns {
		position := from.Libraries[id]
		if _, read := lists[id]; read || position.Done {
			continue
		}
		one := query
		one.CategoryIDs = []int64{id}
		one.HasCursor, one.AfterRank, one.AfterID = position.ID != 0, position.Rank, position.ID
		items, resume, err := s.visibleRecommendations(ctx, age, one, limit)
		if err != nil {
			return nil, nil, err
		}
		lists[id], resumes[id] = items, resume
	}
	out, taken := []DiscoverItem{}, map[int64]int{}
	turn := from.Turn % len(turns)
	for idle := 0; int64(len(out)) < limit && idle < len(turns); turn = (turn + 1) % len(turns) {
		id := turns[turn]
		if taken[id] >= len(lists[id]) {
			idle++
			continue
		}
		out = append(out, lists[id][taken[id]])
		taken[id]++
		idle = 0
	}
	next, more := mixCursor{Turn: turn, Libraries: map[int64]mixPosition{}}, false
	for _, id := range turns {
		position := from.Libraries[id]
		switch list := lists[id]; {
		case position.Done:
		case taken[id] == len(list) && resumes[id] == nil:
			position = mixPosition{Done: true}
		case taken[id] == len(list):
			position = mixPosition{Rank: resumes[id].Rank, ID: resumes[id].ID}
		case taken[id] > 0:
			position = mixPosition{Rank: list[taken[id]-1].Rank, ID: list[taken[id]-1].ID}
		}
		next.Libraries[id] = position
		more = more || !position.Done
	}
	if !more {
		return out, nil, nil
	}
	return out, &next, nil
}
