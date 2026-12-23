package indexer_test

import (
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/acquiring/indexer"
)

type titles struct {
	Items []string `xml:"channel>item>title"`
}

func TestDecodeXMLReadsWhatIndexersReallySend(t *testing.T) {
	for name, tc := range map[string]struct{ body, want string }{
		"another character set":  {"<?xml version=\"1.0\" encoding=\"ISO-8859-1\"?><rss><channel><item><title>Caf\xe9</title></item></channel></rss>", "Caf\u00e9"},
		"an HTML entity":         {"<rss><channel><item><title>A&nbsp;B</title></item></channel></rss>", "A\u00a0B"},
		"a control character":    {"<rss><channel><item><title>A\x02B</title></item><item><title>C</title></item></channel></rss>", "AB|C"},
		"a byte that is no text": {"<rss><channel><item><title>A\xffB</title></item><item><title>C</title></item></channel></rss>", "A\ufffdB|C"},
	} {
		var got titles
		if err := indexer.DecodeXML([]byte(tc.body), &got); err != nil || strings.Join(got.Items, "|") != tc.want {
			t.Errorf("%s: titles = %q, %v; want %q", name, got.Items, err, tc.want)
		}
	}
	if err := indexer.DecodeXML([]byte("<rss><channel><item><title>A</title>"), &titles{}); err == nil {
		t.Error("an answer cut off was taken for a whole one")
	}
}

func TestSearch_AnErrorAnswerSaysWhy(t *testing.T) {
	client := indexer.NewClient(newTestClient(t, &recordingTransport{body: `<?xml version="1.0"?><error code="203" description="Function not available"/>`}), "http://indexer.local", "")
	_, err := client.Search(t.Context(), indexer.SearchRequest{Query: "x"})
	if err == nil || !strings.Contains(err.Error(), "error 203: Function not available") {
		t.Errorf("Search = %v, want the indexer's own reason", err)
	}
}
