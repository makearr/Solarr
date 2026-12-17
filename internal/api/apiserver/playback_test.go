package apiserver_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/settings"
)

type fakePlayback struct {
	files []apiserver.PlaybackFile
	err   error
	works []int64
}

func (f *fakePlayback) WorksOfFile(context.Context, int64) ([]int64, error) { return f.works, nil }

func (f *fakePlayback) LocatePlayback(context.Context, int64) ([]apiserver.PlaybackFile, error) {
	return f.files, f.err
}

func writeFixtureMedia(t *testing.T, fixture worksFixture, path string, content string) {
	t.Helper()
	if err := fixture.fsys.MkdirAll("/media/music", 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	file, err := fixture.fsys.Create(path)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := file.Write([]byte(content)); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if err := file.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestPlayback_InfoAndRangedStream(t *testing.T) {
	fixture := newWorksFixture(t)
	category, root := fixture.createCategoryWithRoot(t, "Music", "/media/music")
	user := fixture.createUser(t, "listener", settings.RoleReadonly)
	if err := fixture.cache.SetCategoryAccess(t.Context(), user.ID, category.ID, settings.PermissionRead); err != nil {
		t.Fatalf("SetCategoryAccess: %v", err)
	}
	cookies := fixture.signIn(t, "listener")
	writeFixtureMedia(t, fixture, "/media/music/a.flac", "0123456789")
	fixture.playback.files = []apiserver.PlaybackFile{{
		MediaObjectID: 5, AbsolutePath: "/media/music/a.flac", RootFolderID: root.ID, DurationMs: 61000, AudioCodec: "flac",
	}}

	info := fixture.do(authedGet(t, cookies, "/api/v1/files/5/playback"))
	if info.Code != http.StatusOK {
		t.Fatalf("playback status %d (%s)", info.Code, info.Body)
	}
	for _, want := range []string{`"kind":"audio"`, `"direct_play_likely":true`, `"duration_ms":61000`, `"transcode_available":false`} {
		if !strings.Contains(info.Body.String(), want) {
			t.Errorf("playback body %s lacks %s", info.Body, want)
		}
	}

	request := authedGet(t, cookies, "/api/v1/files/5/stream")
	request.Header.Set("Range", "bytes=2-5")
	stream := fixture.do(request)
	if stream.Code != http.StatusPartialContent || stream.Body.String() != "2345" {
		t.Fatalf("stream = %d %q, want 206 and the range", stream.Code, stream.Body)
	}
}

func TestPlayback_AFileOutsideTheCallersLibrariesDoesNotExist(t *testing.T) {
	fixture := newWorksFixture(t)
	_, root := fixture.createCategoryWithRoot(t, "Music", "/media/music")
	fixture.createUser(t, "stranger", settings.RoleReadonly)
	cookies := fixture.signIn(t, "stranger")
	writeFixtureMedia(t, fixture, "/media/music/a.flac", "0123456789")
	fixture.playback.files = []apiserver.PlaybackFile{{MediaObjectID: 5, AbsolutePath: "/media/music/a.flac", RootFolderID: root.ID}}

	for _, path := range []string{"playback", "stream", "transcode"} {
		if got := fixture.do(authedGet(t, cookies, "/api/v1/files/5/"+path)).Code; got != http.StatusNotFound {
			t.Errorf("%s of a file the caller cannot read = %d, want 404", path, got)
		}
	}
}

func TestPlayback_ConvertingIsRefusedWithoutFFmpegWiring(t *testing.T) {
	fixture := newWorksFixture(t)
	category, root := fixture.createCategoryWithRoot(t, "Video", "/media/video")
	user := fixture.createUser(t, "viewer", settings.RoleReadonly)
	if err := fixture.cache.SetCategoryAccess(t.Context(), user.ID, category.ID, settings.PermissionRead); err != nil {
		t.Fatalf("SetCategoryAccess: %v", err)
	}
	cookies := fixture.signIn(t, "viewer")
	fixture.playback.files = []apiserver.PlaybackFile{{MediaObjectID: 6, AbsolutePath: "/media/video/a.mkv", RootFolderID: root.ID}}

	if got := fixture.do(authedGet(t, cookies, "/api/v1/files/6/transcode")).Code; got != http.StatusServiceUnavailable {
		t.Fatalf("transcode without a service = %d, want 503", got)
	}
}

func TestDirectPlayLikely(t *testing.T) {
	for _, test := range []struct {
		name string
		file apiserver.PlaybackFile
		kind string
		want bool
	}{
		{"flac", apiserver.PlaybackFile{AbsolutePath: "/a.flac", AudioCodec: "flac"}, "audio", true},
		{"alac in m4a", apiserver.PlaybackFile{AbsolutePath: "/a.m4a", AudioCodec: "alac"}, "audio", false},
		{"wma", apiserver.PlaybackFile{AbsolutePath: "/a.wma"}, "audio", false},
		{"h264 mp4", apiserver.PlaybackFile{AbsolutePath: "/a.mp4", VideoCodec: "h264", AudioCodec: "aac"}, "video", true},
		{"hevc mp4", apiserver.PlaybackFile{AbsolutePath: "/a.mp4", VideoCodec: "hevc", AudioCodec: "aac"}, "video", false},
		{"ac3 in mp4", apiserver.PlaybackFile{AbsolutePath: "/a.mp4", VideoCodec: "h264", AudioCodec: "ac3"}, "video", false},
		{"mkv", apiserver.PlaybackFile{AbsolutePath: "/a.mkv", VideoCodec: "h264", AudioCodec: "aac"}, "video", false},
		{"unprobed mp4", apiserver.PlaybackFile{AbsolutePath: "/a.mp4"}, "video", true},
	} {
		if got := apiserver.DirectPlayLikelyForTest(test.file, test.kind); got != test.want {
			t.Errorf("%s: DirectPlayLikely = %v, want %v", test.name, got, test.want)
		}
	}
}

func TestTranscodeTarget(t *testing.T) {
	file := apiserver.PlaybackFile{VideoKbps: 3000}
	for _, test := range []struct {
		name            string
		quality         string
		policy          settings.StreamingSettings
		file            apiserver.PlaybackFile
		height, bitrate int64
	}{
		{"original keeps size and the source's bitrate", "", settings.StreamingSettings{VideoKbps: 6000}, file, 0, 3000},
		{"original of an unmeasured file takes the setting", "original", settings.StreamingSettings{VideoKbps: 6000}, apiserver.PlaybackFile{}, 0, 6000},
		{"original obeys the height cap", "original", settings.StreamingSettings{MaxHeight: 1080, VideoKbps: 6000}, file, 1080, 3000},
		{"720p", "720p", settings.StreamingSettings{VideoKbps: 6000}, apiserver.PlaybackFile{}, 720, 4000},
		{"a profile never exceeds the source bitrate", "480p", settings.StreamingSettings{}, apiserver.PlaybackFile{VideoKbps: 900}, 480, 900},
		{"the cap wins over a taller profile", "1080p", settings.StreamingSettings{MaxHeight: 720}, apiserver.PlaybackFile{}, 720, 8000},
	} {
		height, bitrate := apiserver.TranscodeTargetForTest(test.quality, test.policy, test.file)
		if height != test.height || bitrate != test.bitrate {
			t.Errorf("%s: got %dp %dk, want %dp %dk", test.name, height, bitrate, test.height, test.bitrate)
		}
	}
}

func TestFilePreview_ServedToWhoMayReadTheFileAndNotToAnyoneElse(t *testing.T) {
	fixture := newWorksFixture(t)
	category, root := fixture.createCategoryWithRoot(t, "Video", "/media/video")
	viewer := fixture.createUser(t, "viewer", settings.RoleReadonly)
	if err := fixture.cache.SetCategoryAccess(t.Context(), viewer.ID, category.ID, settings.PermissionRead); err != nil {
		t.Fatal(err)
	}
	fixture.createUser(t, "stranger", settings.RoleReadonly)
	fixture.playback.files = []apiserver.PlaybackFile{{MediaObjectID: 7, AbsolutePath: "/media/video/a.mkv", RootFolderID: root.ID, Kind: "video"}}
	if err := fixture.fsys.MkdirAll("/config/previews/0", 0o755); err != nil {
		t.Fatal(err)
	}
	picture, err := fixture.fsys.Create("/config/previews/0/7-sheet.jpg")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = picture.Write([]byte("jpeg bytes"))
	_ = picture.Close()

	seen := fixture.do(authedGet(t, fixture.signIn(t, "viewer"), "/api/v1/files/7/preview/sheet"))
	if seen.Code != http.StatusOK || seen.Body.String() != "jpeg bytes" || seen.Header().Get("Content-Type") != "image/jpeg" {
		t.Errorf("viewer: %d %q %q, want the picture", seen.Code, seen.Body, seen.Header().Get("Content-Type"))
	}
	if got := fixture.do(authedGet(t, fixture.signIn(t, "viewer"), "/api/v1/files/7/preview/frame")).Code; got != http.StatusNoContent {
		t.Errorf("a picture never made = %d, want 204", got)
	}
	if got := fixture.do(authedGet(t, fixture.signIn(t, "stranger"), "/api/v1/files/7/preview/sheet")).Code; got != http.StatusNotFound {
		t.Errorf("a file the caller cannot read = %d, want 404", got)
	}
	if got := fixture.do(authedGet(t, fixture.signIn(t, "viewer"), "/api/v1/files/7/preview/poster")).Code; got != http.StatusBadRequest && got != http.StatusNotFound {
		t.Errorf("an unknown kind = %d, want 400", got)
	}
	fixture.playback.files = []apiserver.PlaybackFile{{MediaObjectID: 7, AbsolutePath: "/media/video/a.pdf", RootFolderID: root.ID}}
	if got := fixture.do(authedGet(t, fixture.signIn(t, "viewer"), "/api/v1/files/7/preview/frame")).Code; got != http.StatusNoContent {
		t.Errorf("a document's frame = %d, want 204", got)
	}
}

// SEC-13: a file of a work an account is kept from is as missing as the work.
func TestPlayback_AFileOfABlockedWorkIsNotFound(t *testing.T) {
	fixture := newWorksFixture(t)
	category, root := fixture.createCategoryWithRoot(t, "Music", "/media/music")
	user := fixture.createUser(t, "listener", settings.RoleReadonly)
	if err := fixture.cache.SetCategoryAccess(t.Context(), user.ID, category.ID, settings.PermissionRead); err != nil {
		t.Fatal(err)
	}
	if err := fixture.cache.SetUserBlockedTags(t.Context(), user.ID, []settings.UserBlockedTag{{TagID: 1, Name: "Rock"}}); err != nil {
		t.Fatal(err)
	}
	cookies := fixture.signIn(t, "listener")
	writeFixtureMedia(t, fixture, "/media/music/a.flac", "0123456789")
	fixture.playback.files = []apiserver.PlaybackFile{{MediaObjectID: 5, AbsolutePath: "/media/music/a.flac", RootFolderID: root.ID, AudioCodec: "flac"}}
	fixture.playback.works = []int64{7}
	fixture.workEditor.carrying = map[int64]bool{7: true}

	for _, target := range []string{"/api/v1/files/5/playback", "/api/v1/files/5/stream", "/api/v1/files/5/preview"} {
		if recorder := fixture.do(authedGet(t, cookies, target)); recorder.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404 for a blocked work's file", target, recorder.Code)
		}
	}
	fixture.workEditor.carrying = map[int64]bool{}
	if recorder := fixture.do(authedGet(t, cookies, "/api/v1/files/5/playback")); recorder.Code != http.StatusOK {
		t.Errorf("a file of an unblocked work = %d, want 200", recorder.Code)
	}
}

// SEC-13: a file placed in two roots plays from the root the caller may read, even when it is not the file's first path.
func TestPlayback_AFileInSeveralRootsPlaysFromTheOneTheCallerMayRead(t *testing.T) {
	fixture := newWorksFixture(t)
	_, hidden := fixture.createCategoryWithRoot(t, "Hidden", "/media/hidden")
	readable, shared := fixture.createCategoryWithRoot(t, "Music", "/media/music")
	user := fixture.createUser(t, "listener", settings.RoleReadonly)
	if err := fixture.cache.SetCategoryAccess(t.Context(), user.ID, readable.ID, settings.PermissionRead); err != nil {
		t.Fatal(err)
	}
	cookies := fixture.signIn(t, "listener")
	writeFixtureMedia(t, fixture, "/media/music/a.flac", "readable")
	fixture.playback.files = []apiserver.PlaybackFile{
		{MediaObjectID: 5, AbsolutePath: "/media/hidden/a.flac", RootFolderID: hidden.ID, AudioCodec: "flac"},
		{MediaObjectID: 5, AbsolutePath: "/media/music/a.flac", RootFolderID: shared.ID, AudioCodec: "flac"},
	}

	if stream := fixture.do(authedGet(t, cookies, "/api/v1/files/5/stream")); stream.Code != http.StatusOK || stream.Body.String() != "readable" {
		t.Errorf("stream = %d %q, want 200 from the readable root", stream.Code, stream.Body)
	}
	fixture.playback.files = fixture.playback.files[:1]
	if got := fixture.do(authedGet(t, cookies, "/api/v1/files/5/stream")).Code; got != http.StatusNotFound {
		t.Errorf("stream of a file only in a hidden root = %d, want 404", got)
	}
}

func TestPlayback_RemuxIsRefusedForAudioAndWithoutFFmpegAndHiddenFromAStranger(t *testing.T) {
	fixture := newWorksFixture(t)
	category, root := fixture.createCategoryWithRoot(t, "Video", "/media/video")
	viewer := fixture.createUser(t, "viewer", settings.RoleReadonly)
	if err := fixture.cache.SetCategoryAccess(t.Context(), viewer.ID, category.ID, settings.PermissionRead); err != nil {
		t.Fatalf("SetCategoryAccess: %v", err)
	}
	fixture.createUser(t, "stranger", settings.RoleReadonly)
	viewerCookies, strangerCookies := fixture.signIn(t, "viewer"), fixture.signIn(t, "stranger")
	fixture.playback.files = []apiserver.PlaybackFile{{MediaObjectID: 6, AbsolutePath: "/media/video/a.mkv", RootFolderID: root.ID}}
	if got := fixture.do(authedGet(t, viewerCookies, "/api/v1/files/6/remux?audio_track=1")).Code; got != http.StatusServiceUnavailable {
		t.Errorf("remux without ffmpeg = %d, want 503", got)
	}
	fixture.playback.files = []apiserver.PlaybackFile{{MediaObjectID: 7, AbsolutePath: "/media/video/a.flac", RootFolderID: root.ID}}
	if got := fixture.do(authedGet(t, viewerCookies, "/api/v1/files/7/remux")).Code; got != http.StatusBadRequest {
		t.Errorf("remux of an audio file = %d, want 400", got)
	}
	if got := fixture.do(authedGet(t, strangerCookies, "/api/v1/files/7/remux")).Code; got != http.StatusNotFound {
		t.Errorf("remux of a file the caller cannot read = %d, want 404", got)
	}
}
