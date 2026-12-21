package apiserver_test

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/db/settings"
)

func TestLibrarySettings_ReadWithDefinitionsThenChangedByKeyAndRefusedWhenWrong(t *testing.T) {
	fixture, cookies, id := adminWithLibrary(t)
	path := "/api/v1/libraries/" + strconv.FormatInt(id, 10) + "/settings"
	read := func() map[string]gen.LibrarySettingDefinition {
		recorder := fixture.do(authedGet(t, cookies, path))
		if recorder.Code != http.StatusOK {
			t.Fatalf("GET status = %d (%s)", recorder.Code, recorder.Body)
		}
		var view gen.LibrarySettings
		if err := json.Unmarshal(recorder.Body.Bytes(), &view); err != nil {
			t.Fatal(err)
		}
		byKey := map[string]gen.LibrarySettingDefinition{}
		for _, entry := range view.Settings {
			byKey[entry.Key] = entry
		}
		return byKey
	}
	delay := read()["acquisition.protocol_delay_minutes"]
	if delay.Section != "quality" || delay.Value != float64(0) || delay.Default != float64(0) {
		t.Fatalf("delay definition = %+v, want section quality at its default 0", delay)
	}
	if recorder := fixture.do(authedPatch(t, cookies, path, `{"values":{"acquisition.protocol_delay_minutes":75,"acquisition.preferred_protocol":"usenet"}}`)); recorder.Code != http.StatusOK {
		t.Fatalf("PATCH status = %d (%s)", recorder.Code, recorder.Body)
	}
	if got := read(); got["acquisition.protocol_delay_minutes"].Value != float64(75) || got["acquisition.preferred_protocol"].Value != "usenet" {
		t.Errorf("after PATCH = %+v, want 75 and usenet", got)
	}
	bad := fixture.do(authedPatch(t, cookies, path, `{"values":{"acquisition.protocol_delay_minutes":-1,"no.such.key":true}}`))
	if bad.Code != http.StatusBadRequest || !strings.Contains(bad.Body.String(), "acquisition.protocol_delay_minutes") || !strings.Contains(bad.Body.String(), "no.such.key") {
		t.Errorf("bad PATCH = %d (%s), want 400 naming both keys", bad.Code, bad.Body)
	}
	if read()["acquisition.protocol_delay_minutes"].Value != float64(75) {
		t.Error("a refused change moved the value")
	}
}

// The TV module's two file keys travel through the file management form and land in the library's settings.
func TestFileManagement_TheModulesKeysAreSavedAsLibrarySettingsAndReadBack(t *testing.T) {
	settings.RegisterLibrarySettings(
		settings.LibrarySettingDef{Key: settings.MonitorNewSeasonsKeyID, Kind: settings.KindBool, Section: "files", Default: "true", MediaTypes: []string{"tv"}},
		settings.LibrarySettingDef{Key: settings.EpisodeTitleRequiredKeyID, Kind: settings.KindString, Section: "files", Default: `"always"`, Choices: []string{"always", "bulk_season", "never"}, MediaTypes: []string{"tv"}},
	)
	fixture := newWorksFixture(t)
	fixture.createUser(t, "admin", settings.RoleAdmin)
	cookies := fixture.signIn(t, "admin")
	series, err := fixture.cache.CreateCategory(t.Context(), "tv", "Series", 10)
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/v1/categories/" + strconv.FormatInt(series.ID, 10) + "/file-management"
	var form map[string]any
	if err := json.Unmarshal(fixture.do(authedGet(t, cookies, path)).Body.Bytes(), &form); err != nil {
		t.Fatal(err)
	}
	if form["monitor_new_seasons"] != true || form["episode_title_required"] != "always" {
		t.Fatalf("a new library reads monitor_new_seasons=%v, episode_title_required=%v, want true and always", form["monitor_new_seasons"], form["episode_title_required"])
	}
	form["monitor_new_seasons"], form["episode_title_required"] = false, "never"
	body, _ := json.Marshal(form)
	if recorder := fixture.do(authedPut(t, cookies, path, string(body))); recorder.Code != http.StatusOK {
		t.Fatalf("PUT status = %d (%s)", recorder.Code, recorder.Body)
	}
	category, _ := fixture.cache.Snapshot().Category(series.ID)
	if saved, _ := category.SavedLibraryValue(settings.MonitorNewSeasonsKeyID); saved != "false" {
		t.Errorf("monitor_new_seasons saved = %q, want false", saved)
	}
	if saved, _ := category.SavedLibraryValue(settings.EpisodeTitleRequiredKeyID); saved != `"never"` {
		t.Errorf("episode_title_required saved = %q, want \"never\"", saved)
	}
	form["episode_title_required"] = "sometimes"
	body, _ = json.Marshal(form)
	if recorder := fixture.do(authedPut(t, cookies, path, string(body))); recorder.Code != http.StatusBadRequest {
		t.Errorf("PUT of a word no rule has = %d, want 400", recorder.Code)
	}
}

// The files page is drawn from the registry: only the keys the type declares, in its words, with what a library inherits.
func TestLibrarySettings_FileKeysAreOfferedInTheTypesWords(t *testing.T) {
	fixture, cookies, id := adminWithLibrary(t)
	series, err := fixture.cache.CreateCategory(t.Context(), "tv", "Series", 10)
	if err != nil {
		t.Fatal(err)
	}
	read := func(category int64) map[string]gen.LibrarySettingDefinition {
		recorder := fixture.do(authedGet(t, cookies, "/api/v1/libraries/"+strconv.FormatInt(category, 10)+"/settings"))
		var view gen.LibrarySettings
		if err := json.Unmarshal(recorder.Body.Bytes(), &view); err != nil {
			t.Fatal(err)
		}
		byKey := map[string]gen.LibrarySettingDefinition{}
		for _, entry := range view.Settings {
			byKey[entry.Key] = entry
		}
		return byKey
	}
	music := read(id)
	date := music["files.change_file_date"]
	if date.Name != "Change File Date" || date.Help != "On import." || date.ChoiceLabels == nil || (*date.ChoiceLabels)["release_date"] != "Album Release Date" {
		t.Errorf("change_file_date = %+v, want the music type's words", date)
	}
	if _, offered := music["files.unmonitor_deleted"]; offered {
		t.Error("a key the type does not declare is offered")
	}
	if propers := music["files.propers_repacks"]; propers.Name != "Propers and Repacks" || propers.Card == nil || *propers.Card != "file_management" {
		t.Errorf("propers = %+v, want the registry's own words on its card", propers)
	}
	television := read(series.ID)
	if got := television["files.import_extra_files"].Value; got != true {
		t.Errorf("import_extra_files = %v, want the type's default true", got)
	}
	extensions := television["files.extra_file_extensions"]
	if list, ok := extensions.Value.([]any); !ok || len(list) != 1 || list[0] != "srt" || extensions.ShowWhen == nil || *extensions.ShowWhen != "files.import_extra_files" {
		t.Errorf("extensions = %+v, want the type's list shown with the import switch", extensions)
	}

	path := "/api/v1/libraries/" + strconv.FormatInt(series.ID, 10) + "/settings"
	if recorder := fixture.do(authedPatch(t, cookies, path, `{"values":{"files.extra_file_extensions":[" .NFO","nfo",""]}}`)); recorder.Code != http.StatusOK {
		t.Fatalf("PATCH = %d (%s)", recorder.Code, recorder.Body)
	}
	if list, ok := read(series.ID)["files.extra_file_extensions"].Value.([]any); !ok || len(list) != 1 || list[0] != "nfo" {
		t.Errorf("tidied extensions = %v, want [nfo]", list)
	}
	for _, refused := range []string{`{"values":{"files.chmod_folder":"055"}}`, `{"values":{"files.extra_file_extensions":["n/o"]}}`} {
		if recorder := fixture.do(authedPatch(t, cookies, path, refused)); recorder.Code != http.StatusBadRequest {
			t.Errorf("%s = %d, want 400", refused, recorder.Code)
		}
	}
}
