package apiserver

import (
	"os"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/db/settings"
)

// Every registered setting is findable: it names a page, and the web application has a route for it.
func TestSettingPages_EveryRegisteredSettingHasARoutedPage(t *testing.T) {
	routes, err := os.ReadFile("../../../web/src/app/router.tsx")
	if err != nil {
		t.Fatal(err)
	}
	routed := func(path string) bool { return strings.Contains(string(routes), `path: "`+path+`"`) }
	for _, def := range settings.NewDefaultRegistry().All() {
		path, _, _ := strings.Cut(settingPage(def.Key), "?")
		if path == "" || !routed(path) {
			t.Errorf("%s: page %q is not a route", def.Key, settingPage(def.Key))
		}
	}
	for _, def := range settings.LibrarySettingDefs() {
		page := librarySettingPage(def.Key, def.Section)
		if !strings.HasPrefix(page, "/") {
			page = "/library/$categoryId/" + page
		}
		if !routed(page) {
			t.Errorf("%s (%s): page %q is not a route", def.Key, def.Section, page)
		}
	}
}
