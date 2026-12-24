package apiserver

import (
	"context"
	"maps"
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/identify/findings"
)

type storedFindings struct {
	LibraryFindings
	rows map[int64]FindingRow
	open map[findings.Key]int64
}

func (s storedFindings) Finding(_ context.Context, id int64) (FindingRow, bool, error) {
	row, found := s.rows[id]
	return row, found, nil
}

func (s storedFindings) OpenFindings(context.Context, []int64) (map[findings.Key]int64, error) {
	return maps.Clone(s.open), nil
}

// "Fix all safe" never carries a destructive or review check with it, and chosen ids outside the caller's roots are left out.
func TestFixSelection(t *testing.T) {
	row := func(id int64, check findings.Key, root int64) FindingRow {
		return FindingRow{ID: id, Check: check, State: findings.Open, RootFolderID: root}
	}
	server := &Server{findings: storedFindings{
		rows: map[int64]FindingRow{
			1: row(1, findings.AudioTruncated, 1), 2: row(2, findings.AudioFakeLossless, 1), 3: row(3, findings.TagWriteAudioChanged, 1),
			4: row(4, findings.AudioCorrupt, 9),
		},
		open: map[findings.Key]int64{findings.AudioTruncated: 5, findings.AudioCorrupt: 2, findings.AudioFakeLossless: 4},
	}}
	named := []string{string(findings.AudioTruncated), string(findings.AudioCorrupt), string(findings.AudioFakeLossless)}
	request, counts, err := server.fixSelection(t.Context(), gen.FindingsFixRequest{Checks: &named, Excluded: &[]int64{1, 2}}, []int64{1})
	if err != nil {
		t.Fatal(err)
	}
	if want := []findings.Key{findings.AudioCorrupt, findings.AudioTruncated}; !reflect.DeepEqual(request.Checks, want) {
		t.Errorf("checks = %v, want %v", request.Checks, want)
	}
	if want := (map[findings.Key]int64{findings.AudioCorrupt: 2, findings.AudioTruncated: 4}); !maps.Equal(counts, want) {
		t.Errorf("counts = %v, want %v", counts, want)
	}
	request, counts, err = server.fixSelection(t.Context(), gen.FindingsFixRequest{Ids: &[]int64{2, 3, 4, 7}}, []int64{1})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(request.IDs, []int64{2}) || !maps.Equal(counts, map[findings.Key]int64{findings.AudioFakeLossless: 1}) {
		t.Errorf("ids = %v, counts = %v", request.IDs, counts)
	}
}
