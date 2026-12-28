package apiserver_test

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"sync"
	"testing"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/settings"
)

type fakeDefects struct {
	rows       []apiserver.DefectRow
	lastRoots  []int64
	countRoots []int64
}

func (f *fakeDefects) ListDefects(_ context.Context, roots []int64, _ int64, limit int) ([]apiserver.DefectRow, error) {
	f.lastRoots = roots
	return f.rows[:min(limit, len(f.rows))], nil
}

func (f *fakeDefects) CountDefects(_ context.Context, roots []int64) (int64, error) {
	f.countRoots = roots
	return int64(len(f.rows)), nil
}

func (f *fakeDefects) ResolveDefects(context.Context, []int64, []int64) (apiserver.DefectOutcome, error) {
	return apiserver.DefectOutcome{}, nil
}

type fakeFilesCounters struct {
	figures apiserver.FilesCountFigures
	asked   []int64

	mu       sync.Mutex
	recorded map[int64]int
}

func (f *fakeFilesCounters) RecordDuplicates(_ context.Context, categoryID int64, groups int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.recorded == nil {
		f.recorded = map[int64]int{}
	}
	f.recorded[categoryID] = groups
	return nil
}

func (f *fakeFilesCounters) duplicatesOf(categoryID int64) (int, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	groups, recorded := f.recorded[categoryID]
	return groups, recorded
}

func (f *fakeFilesCounters) FilesCounts(_ context.Context, categoryIDs []int64) (apiserver.FilesCountFigures, error) {
	f.asked = categoryIDs
	return f.figures, nil
}

// One list of defective files across every library, each naming its library, and one for a single library.
func TestListDefects_SpansLibrariesAndNamesEachOnesLibrary(t *testing.T) {
	fixture := newWorksFixture(t)
	first, firstRoot := fixture.createCategoryWithRoot(t, "Music", "/media/music")
	second, secondRoot := fixture.createCategoryWithRoot(t, "Films", "/media/films")
	fixture.defects.rows = []apiserver.DefectRow{
		{MediaObjectID: 1, RootFolderID: firstRoot.ID, RelPath: "a.flac", Reason: "empty"},
		{MediaObjectID: 2, RootFolderID: secondRoot.ID, RelPath: "b.mkv", Reason: "decode_error"},
	}
	fixture.createUser(t, "admin", settings.RoleAdmin)
	cookies := fixture.signIn(t, "admin")

	recorder := fixture.do(authedGet(t, cookies, "/api/v1/library/defects"))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	var page struct {
		Total int64 `json:"total"`
		Items []struct {
			ID       int64 `json:"media_object_id"`
			Category int64 `json:"category_id"`
		} `json:"items"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if page.Total != 2 || len(page.Items) != 2 || page.Items[0].Category != first.ID || page.Items[1].Category != second.ID {
		t.Errorf("page = %+v, want both files each naming its library", page)
	}
	if !reflect.DeepEqual(fixture.defects.lastRoots, []int64{firstRoot.ID, secondRoot.ID}) {
		t.Errorf("roots = %v, want every readable library's", fixture.defects.lastRoots)
	}

	if recorder := fixture.do(authedGet(t, cookies, "/api/v1/library/defects?category_id="+itoa(second.ID))); recorder.Code != http.StatusOK ||
		!reflect.DeepEqual(fixture.defects.lastRoots, []int64{secondRoot.ID}) {
		t.Errorf("one library: status %d, roots %v, want only its own root", recorder.Code, fixture.defects.lastRoots)
	}
	if recorder := fixture.do(authedGet(t, cookies, "/api/v1/library/defects?category_id=999")); recorder.Code != http.StatusNotFound {
		t.Errorf("unknown library: status = %d, want 404", recorder.Code)
	}
}

// The tab figures are the counters' sum; a figure never counted stays absent.
func TestGetFilesCounts_AnswersTheCounterFiguresOfTheLibrariesTheCallerReads(t *testing.T) {
	fixture := newWorksFixture(t)
	category, _ := fixture.createCategoryWithRoot(t, "Music", "/media/music")
	unidentified := int64(4)
	fixture.filesCounters.figures = apiserver.FilesCountFigures{Unidentified: &unidentified}
	fixture.createUser(t, "admin", settings.RoleAdmin)
	cookies := fixture.signIn(t, "admin")

	recorder := fixture.do(authedGet(t, cookies, "/api/v1/library/files-counts"))
	if recorder.Code != http.StatusOK || recorder.Body.String() != "{\"unidentified\":4}\n" && recorder.Body.String() != "{\"unidentified\":4}" {
		t.Fatalf("status = %d, body = %q, want only the counted figure", recorder.Code, recorder.Body.String())
	}
	if !reflect.DeepEqual(fixture.filesCounters.asked, []int64{category.ID}) {
		t.Errorf("asked = %v, want the readable library", fixture.filesCounters.asked)
	}
}
