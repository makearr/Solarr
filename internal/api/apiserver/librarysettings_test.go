package apiserver_test

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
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
