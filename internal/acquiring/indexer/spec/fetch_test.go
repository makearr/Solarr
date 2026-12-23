package spec

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/acquiring/indexer"
)

// binaryTorrent holds the bytes of a real one's piece hashes: no text, so no character set.
const binaryTorrent = "d8:announce3:url4:infod6:lengthi1e4:name1:a12:piece lengthi1e6:pieces20:\xff\xfe\x80\x81\xe9\x00\x01\x02\x03\x04\x90\x91\x92\x93\x94\x95\x96\x97\x98\x99ee"

func TestFetchHandsATorrentOverByteForByte(t *testing.T) {
	for _, contentType := range []string{"application/x-bittorrent", "text/html; charset=windows-1251", ""} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", contentType)
			_, _ = w.Write([]byte(binaryTorrent))
		}))
		spec := htmlSpec()
		spec.Download = nil
		spec.Encoding = "windows-1251"
		got, err := testDriver(t, spec, server, nil).Fetch(t.Context(), server.URL+"/file/1.torrent")
		if err != nil || string(got) != binaryTorrent {
			t.Errorf("content type %q: Fetch = %q, %v; want the file untouched", contentType, got, err)
		}
		server.Close()
	}
}

// An API site "signs in" with one request that proves the key; its answer is JSON and holds no form.
func TestGetLoginProvesAnAPIKeyWithoutAForm(t *testing.T) {
	var proofs int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/torrents" && r.URL.Query().Get("per_page") == "1" {
			proofs++
			if r.Header.Get("Authorization") != "Bearer good-key" {
				_, _ = w.Write([]byte(`{"message":"Unauthenticated."}`))
				return
			}
			_, _ = w.Write([]byte(`{"data":[]}`))
			return
		}
		_, _ = w.Write([]byte(`<table><tr class="row"><td><a class="title" href="/details/1">Alpha Beta</a><a class="dl" href="/dl/1">x</a></td></tr></table>`))
	}))
	defer server.Close()
	spec := htmlSpec()
	spec.Login = &Login{
		Method: "get", Path: "api/torrents", Inputs: map[string]string{"per_page": "1"},
		Error: []ErrorSelector{{Selector: `:root:contains("Unauthenticated")`}},
	}
	spec.Search.Headers = map[string][]string{"Authorization": {"Bearer {{ .Config.apikey }}"}}
	driver := testDriver(t, spec, server, map[string]string{"apikey": "good-key"})
	if _, err := driver.Capabilities(t.Context()); err != nil || proofs != 1 {
		t.Errorf("Capabilities = %v after %d proofs, want the key accepted by one", err, proofs)
	}
	if _, err := driver.Search(t.Context(), indexer.SearchRequest{Query: "alpha"}); err != nil {
		t.Errorf("Search = %v, want the site searched", err)
	}
	if _, err := testDriver(t, spec, server, map[string]string{"apikey": "bad-key"}).Capabilities(t.Context()); err == nil {
		t.Error("a refused key passed the sign-in")
	}
}

// A site that wants a thank-you first gets it as its spec says, and the file is still found on the details page.
func TestFetchThanksBeforeTheDownload(t *testing.T) {
	var thanked string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/thanks.php":
			_ = r.ParseForm()
			thanked = r.Method + " " + r.Form.Get("torrentid")
			w.WriteHeader(http.StatusNotFound)
		case "/details.php":
			_, _ = w.Write([]byte(`<a class="get" href="/file.php?id=7">download</a>`))
		case "/file.php":
			_, _ = w.Write([]byte(binaryTorrent))
		}
	}))
	defer server.Close()
	spec := htmlSpec()
	before := &Before{Path: "thanks.php", Method: "post", Inputs: map[string]string{"torrentid": "{{ .DownloadUri.Query.id }}"}}
	for name, download := range map[string]*Download{
		"/details.php?id=7": {Before: before, Selectors: []Extractor{{Selector: "a.get", Attribute: "href"}}},
		"/file.php?id=7":    {Before: before},
	} {
		thanked, spec.Download = "", download
		got, err := testDriver(t, spec, server, nil).Fetch(t.Context(), server.URL+name)
		if err != nil || string(got) != binaryTorrent || thanked != "POST 7" {
			t.Errorf("%s: Fetch = %q, %v, thanked %q; want the file after a thank-you for 7", name, got, err, thanked)
		}
	}
}

func TestFetchReadsTheHashFromTheRequestBefore(t *testing.T) {
	const hash = "0123456789abcdef0123456789abcdef01234567"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/hash.php" && r.URL.Query().Get("id") == "7" {
			_, _ = w.Write([]byte("<ul><li>" + hash + "</li></ul>"))
		}
	}))
	defer server.Close()
	spec := htmlSpec()
	spec.Download = &Download{
		Before:   &Before{Path: "hash.php", Inputs: map[string]string{"id": "{{ .DownloadUri.Query.id }}"}},
		Infohash: &Infohash{Hash: &Extractor{Selector: "li:first-child"}, UseBeforeResponse: "true"},
	}
	got, err := testDriver(t, spec, server, nil).Fetch(t.Context(), server.URL+"/details.php?id=7")
	if err != nil || !strings.Contains(string(got), hash) {
		t.Errorf("Fetch = %q, %v; want a magnet of the hash", got, err)
	}
}
