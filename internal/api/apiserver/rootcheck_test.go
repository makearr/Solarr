package apiserver_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

func TestCheckRootFolder_SaysWhatIsDoubtfulAboutAFolder(t *testing.T) {
	fsys := fsx.NewMem(clock.NewFakeAtEpoch())
	for _, directory := range []string{"/media/music/sub", "/media/music2", "/srv/done/tv", "/inside", "/proc/self"} {
		if err := fsys.MkdirAll(directory, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	table, err := fsys.Create("/proc/self/mountinfo")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = table.Write([]byte("25 1 0:23 / / rw - overlay overlay rw\n40 25 8:1 / /media rw - ext4 /dev/sda1 rw\n41 25 8:2 / /srv rw - ext4 /dev/sda2 rw\n"))
	if err := table.Close(); err != nil {
		t.Fatal(err)
	}
	fixture := newSetupFixture(t, apiserver.FilesystemRoots{FS: fsys})
	claimed := fixture.post(t, "/api/v1/setup/admin", `{"username":"boss","password":"correct horse battery"}`)
	cookies := claimed.Result().Cookies()
	if _, err := fixture.cache.CreateRootFolder(t.Context(), "/media/music", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.cache.CreateDownloadFolder(t.Context(), settings.DownloadFolderRequest{Path: "/srv/done"}); err != nil {
		t.Fatal(err)
	}

	check := func(path string) (string, []string) {
		t.Helper()
		recorder := fixture.authed(t, http.MethodGet, "/api/v1/rootfolders/check?path="+url.QueryEscape(path), "", cookies)
		if recorder.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", path, recorder.Code, recorder.Body)
		}
		var body struct {
			Problem  string
			Warnings []struct{ Code, Path string }
		}
		if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		var warnings []string
		for _, warning := range body.Warnings {
			warnings = append(warnings, strings.TrimSpace(warning.Code+" "+warning.Path))
		}
		return body.Problem, warnings
	}
	for path, want := range map[string][]string{
		"/media/music2":    nil,
		"/media/music":     nil,
		"/media/music/sub": {"inside_root /media/music"},
		"/media":           {"holds_root /media/music"},
		"/srv/done/tv":     {"overlaps_download /srv/done"},
		"/srv":             {"overlaps_download /srv/done"},
		"/inside":          {"container_layer"},
	} {
		if problem, warnings := check(path); problem != "" || !slices.Equal(warnings, want) {
			t.Errorf("%s: %q %v, want %v", path, problem, warnings, want)
		}
	}
	for path, want := range map[string]string{
		`C:\Music`: "Windows path", `\\nas\music`: "Windows path", "D:/x": "Windows path", "music": "not an absolute path", "/gone": "does not exist",
	} {
		if problem, _ := check(path); !strings.Contains(problem, want) {
			t.Errorf("%s: %q", path, problem)
		}
	}
	anonymous := fixture.authed(t, http.MethodGet, "/api/v1/rootfolders/check?path=/media", "", nil)
	if anonymous.Code != http.StatusUnauthorized {
		t.Errorf("anonymous = %d", anonymous.Code)
	}
}

// The check names other folders of the instance, so it is an administrator's.
func TestCheckRootFolder_IsForAdministrators(t *testing.T) {
	fixture := newWorksFixture(t)
	fixture.createUser(t, "member", settings.RoleReadonly)
	recorder := fixture.do(authedGet(t, fixture.signIn(t, "member"), "/api/v1/rootfolders/check?path=/media"))
	if recorder.Code != http.StatusForbidden {
		t.Errorf("a member = %d", recorder.Code)
	}
}
