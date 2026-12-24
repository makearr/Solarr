package apiserver_test

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/secrets"
)

func TestDiagnostics_CarriesNoSecretAndDownloadsWhatWasRead(t *testing.T) {
	fixture := newWorksFixture(t)
	cipher, err := secrets.New(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	fixture.cache.EnableSecrets(cipher)
	fixture.createUser(t, "boss", settings.RoleAdmin)
	fixture.createUser(t, "member", settings.RoleReadonly)
	admin := fixture.signIn(t, "boss")
	if _, err := fixture.cache.CreateIndexer(t.Context(), settings.IndexerRequest{
		Name: "plain indexer", Impl: "newznab", BaseURL: "https://i.invalid/api/urlsecretpart", Enabled: true,
	}, "stored-secret", 1); err != nil {
		t.Fatal(err)
	}
	// Nothing about these lines says the values are secret but their being held.
	slog.New(fixture.logged).Warn("refused", slog.String("error", "server said stored-secret is wrong for /music/x.flac"))

	if got := fixture.do(authedPost(t, fixture.signIn(t, "member"), "/api/v1/system/diagnostics", `{"hide_paths":false}`)).Code; got != http.StatusForbidden {
		t.Errorf("a member = %d", got)
	}
	recorder := fixture.do(authedPost(t, admin, "/api/v1/system/diagnostics", `{"hide_paths":true}`))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d %s", recorder.Code, recorder.Body)
	}
	var bundle struct {
		ID    string `json:"id"`
		Files []struct{ Name, Text string }
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &bundle); err != nil {
		t.Fatal(err)
	}
	all := map[string]string{}
	for _, file := range bundle.Files {
		all[file.Name] = file.Text
		if strings.Contains(file.Text, "stored-secret") || strings.Contains(file.Text, "urlsecretpart") || strings.Contains(file.Text, "/music/x.flac") {
			t.Errorf("%s leaks: %s", file.Name, file.Text)
		}
	}
	if !strings.Contains(all["log.txt"], "server said <redacted> is wrong for <path>") || all["instance.txt"] == "" || all["settings.yaml"] == "" {
		t.Errorf("files = %v", all)
	}

	downloaded := fixture.do(authedGet(t, admin, "/api/v1/system/diagnostics/"+bundle.ID))
	if downloaded.Code != http.StatusOK {
		t.Fatalf("download = %d", downloaded.Code)
	}
	archive, err := zip.NewReader(bytes.NewReader(downloaded.Body.Bytes()), int64(downloaded.Body.Len()))
	if err != nil || len(archive.File) != len(bundle.Files) {
		t.Fatalf("zip: %v", err)
	}
	for _, file := range archive.File {
		reader, err := file.Open()
		if err != nil {
			t.Fatal(err)
		}
		text, err := io.ReadAll(reader)
		if err != nil || string(text) != all[file.Name] {
			t.Errorf("%s differs from what was shown: %v", file.Name, err)
		}
	}
	if got := fixture.do(authedGet(t, admin, "/api/v1/system/diagnostics/other")).Code; got != http.StatusNotFound {
		t.Errorf("another id = %d", got)
	}
}

// Paths hold spaces, a user name may be an ordinary word, and the key of config.yml is held nowhere sealed.
func TestDiagnostics_StrikesPathsWholeAndUsernamesAsWords(t *testing.T) {
	fixture := newWorksFixture(t)
	cipher, err := secrets.New(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	fixture.cache.EnableSecrets(cipher)
	fixture.createUser(t, "boss", settings.RoleAdmin)
	if _, err := fixture.cache.CreateDownloader(t.Context(), settings.DownloaderRequest{Name: "d", Impl: "sabnzbd", BaseURL: "http://d.invalid", Protocol: "usenet"},
		`{"username":"mira","password":"pass-word-x"}`, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.cache.CreateRootFolder(t.Context(), "/srv/my media", ""); err != nil {
		t.Fatal(err)
	}
	logger := slog.New(fixture.logged)
	logger.Warn("mira signed in to miracle", slog.String("path", "/srv/my media/An Artist/An Album: Two/01 x.flac"),
		slog.String("error", "open /elsewhere/Some Band/1.flac: denied"))
	// A short base64 key slips past every pattern, and a folder behind a dash past the path shape.
	logger.Warn("key ab/cd+ef/gh+ij= on volume-/srv/my media/Another Act")

	recorder := fixture.do(authedPost(t, fixture.signIn(t, "boss"), "/api/v1/system/diagnostics", `{"hide_paths":true}`))
	var bundle struct {
		Files []struct{ Name, Text string }
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &bundle); err != nil || recorder.Code != http.StatusOK {
		t.Fatalf("%d %s: %v", recorder.Code, recorder.Body, err)
	}
	all := map[string]string{}
	for _, file := range bundle.Files {
		all[file.Name] = file.Text
		for _, leak := range []string{"An Artist", "An Album", "01 x.flac", "Some Band", "my media", "pass-word-x", "mira signed", "ab/cd", "Another Act"} {
			if strings.Contains(file.Text, leak) {
				t.Errorf("%s leaks %q: %s", file.Name, leak, file.Text)
			}
		}
	}
	if want := "<redacted> signed in to miracle path=<path> error=open <path>: denied"; !strings.Contains(all["log.txt"], want) {
		t.Errorf("log = %s, want %q", all["log.txt"], want)
	}
}
