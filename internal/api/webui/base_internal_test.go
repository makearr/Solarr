package webui

import "testing"

func TestUnderBase_PrefixesTheDocumentsOwnReferences(t *testing.T) {
	document := `<head><link href="/favicon.svg"><script src="/assets/app.js"></script><a href="https://example.org/x">x</a></head>`
	if got := string(underBase([]byte(document), "")); got != document {
		t.Errorf("at the root = %s", got)
	}
	want := `<head><meta name="solarr-base" content="/music&#34;"><link href="/music&#34;/favicon.svg"><script src="/music&#34;/assets/app.js"></script><a href="https://example.org/x">x</a></head>`
	if got := string(underBase([]byte(document), `/music"`)); got != want {
		t.Errorf("under a base = %s", got)
	}
}
