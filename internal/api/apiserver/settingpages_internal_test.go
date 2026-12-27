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

// A link to an address that has moved would work through a redirect; it must name where the page is.
func TestSettingPages_NoneIsAMovedAddress(t *testing.T) {
	moved, err := os.ReadFile("../../../web/src/app/moved.ts")
	if err != nil {
		t.Fatal(err)
	}
	isMoved := func(page string) bool {
		path, _, _ := strings.Cut(page, "?")
		return path != "/files" && strings.Contains(string(moved), `"`+path+`": `)
	}
	if !isMoved("/quality-profiles") {
		t.Fatal("the list of moved addresses was not read")
	}
	for _, entry := range settingPagePrefixes {
		if isMoved(entry.page) {
			t.Errorf("%s: %q has moved", entry.prefix, entry.page)
		}
	}
}
