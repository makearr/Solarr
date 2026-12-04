package apiserver_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/db/settings"
)

type fakeImageCrops struct {
	crops    map[string]apiserver.ImageCropView
	err      error
	subjects []apiserver.ImageSubject
}

func (f *fakeImageCrops) Get(_ context.Context, address string) (apiserver.ImageCropView, bool, error) {
	crop, found := f.crops[address]
	return crop, found, f.err
}

func (f *fakeImageCrops) Set(_ context.Context, address string, crop apiserver.ImageCropView, subject apiserver.ImageSubject) error {
	f.subjects = append(f.subjects, subject)
	if f.err != nil {
		return f.err
	}
	if f.crops == nil {
		f.crops = map[string]apiserver.ImageCropView{}
	}
	f.crops[address] = crop
	return nil
}

func (f *fakeImageCrops) Delete(_ context.Context, address string, subject apiserver.ImageSubject) error {
	f.subjects = append(f.subjects, subject)
	delete(f.crops, address)
	return f.err
}

func (f *fakeImageCrops) Versions(context.Context) (apiserver.ImageVersionsView, error) {
	return apiserver.ImageVersionsView{
		Addresses: map[string]int64{"https://image.tmdb.org/a.jpg": 77}, Works: map[int64]int64{4: 77}, People: map[int64]int64{},
	}, f.err
}

func (f *fakeImageCrops) Original(context.Context, string) ([]byte, string, error) {
	return []byte("image bytes"), "image/jpeg", f.err
}

func TestImageCrop_AreAdministratorOnly(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createUser(t, "listener", settings.RoleReadonly)
	cookies := fixture.signIn(t, "listener")
	for _, request := range []*http.Request{
		authedGet(t, cookies, "/api/v1/images/crop?url=https://image.tmdb.org/a.jpg"),
		authedPut(t, cookies, "/api/v1/images/crop", `{"url":"https://image.tmdb.org/a.jpg","crop":{"x":0,"y":0,"width":1,"height":1}}`),
		authedGet(t, cookies, "/api/v1/images/original?url=https://image.tmdb.org/a.jpg"),
	} {
		if recorder := fixture.do(request); recorder.Code != http.StatusForbidden {
			t.Errorf("%s %s = %d, want 403", request.Method, request.URL.Path, recorder.Code)
		}
	}
}

func TestImageCrop_IsSavedReadBackRemovedAndAnOutsideCropIsRefused(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createUser(t, "admin", settings.RoleAdmin)
	cookies := fixture.signIn(t, "admin")
	address := "https://image.tmdb.org/a.jpg"

	if recorder := fixture.do(authedPut(t, cookies, "/api/v1/images/crop", `{"url":"`+address+`","crop":{"x":0.1,"y":0.2,"width":0.5,"height":0.6}}`)); recorder.Code != http.StatusNoContent {
		t.Fatalf("PUT = %d %s", recorder.Code, recorder.Body)
	}
	var state gen.ImageCropState
	recorder := fixture.do(authedGet(t, cookies, "/api/v1/images/crop?url="+address))
	if recorder.Code != http.StatusOK || json.Unmarshal(recorder.Body.Bytes(), &state) != nil || state.Crop == nil || state.Crop.Width != 0.5 || state.Crop.Y != 0.2 {
		t.Fatalf("GET = %d %s, want the saved crop", recorder.Code, recorder.Body)
	}
	request, err := http.NewRequest(http.MethodDelete, "/api/v1/images/crop?url="+address, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, cookie := range cookies {
		request.AddCookie(cookie)
	}
	if recorder := fixture.do(request); recorder.Code != http.StatusNoContent {
		t.Fatalf("DELETE = %d", recorder.Code)
	}
	recorder = fixture.do(authedGet(t, cookies, "/api/v1/images/crop?url="+address))
	state = gen.ImageCropState{}
	if json.Unmarshal(recorder.Body.Bytes(), &state) != nil || state.Crop != nil {
		t.Errorf("after DELETE the crop is %+v, want none", state.Crop)
	}
	if recorder := fixture.do(authedPut(t, cookies, "/api/v1/images/crop", `{"url":"`+address+`","crop":{"x":0,"y":0,"width":1,"height":1},"subject_type":"person","subject_id":7}`)); recorder.Code != http.StatusNoContent {
		t.Fatalf("PUT with a subject = %d", recorder.Code)
	}
	if got := fixture.imageCrops.subjects[len(fixture.imageCrops.subjects)-1]; got != (apiserver.ImageSubject{Type: "person", ID: 7}) {
		t.Errorf("the subject handed on = %+v, want person 7", got)
	}
	fixture.imageCrops.err = apiserver.ErrBadImageCrop
	if recorder := fixture.do(authedPut(t, cookies, "/api/v1/images/crop", `{"url":"`+address+`","crop":{"x":0.9,"y":0,"width":0.5,"height":1}}`)); recorder.Code != http.StatusBadRequest {
		t.Errorf("a crop outside the picture = %d, want 400", recorder.Code)
	}
	fixture.imageCrops.err = apiserver.ErrImageUnavailable
	if recorder := fixture.do(authedGet(t, cookies, "/api/v1/images/original?url="+address)); recorder.Code != http.StatusNotFound {
		t.Errorf("an unavailable original = %d, want 404", recorder.Code)
	}
}

func TestImageVersions_AnyUserGetsTheVersionsOfCroppedPicturesByAddressAndSubject(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createUser(t, "listener", settings.RoleReadonly)
	cookies := fixture.signIn(t, "listener")
	recorder := fixture.do(authedGet(t, cookies, "/api/v1/images/versions"))
	var got gen.ImageVersions
	if recorder.Code != http.StatusOK || json.Unmarshal(recorder.Body.Bytes(), &got) != nil {
		t.Fatalf("GET = %d %s", recorder.Code, recorder.Body)
	}
	if got.Addresses["https://image.tmdb.org/a.jpg"] != 77 || got.Works["4"] != 77 || len(got.People) != 0 {
		t.Errorf("versions = %+v", got)
	}
}
