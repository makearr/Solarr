package xmltext

import (
	"testing"

	"golang.org/x/text/encoding/unicode"
)

func TestNewDecoder_ReadsWhatToolsWrite(t *testing.T) {
	utf16, err := unicode.UTF16(unicode.LittleEndian, unicode.UseBOM).NewEncoder().String(`<?xml version="1.0" encoding="utf-16"?><a>Méro</a>`)
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{
		"utf-8 with a mark":        "\xef\xbb\xbf<a>Méro</a>",
		"latin-1":                  "<?xml version=\"1.0\" encoding=\"ISO-8859-1\"?><a>M\xe9ro</a>",
		"utf-16":                   utf16,
		"utf-8 labelled utf-16":    `<?xml version="1.0" encoding="utf-16"?><a>Méro</a>`,
		"utf-8 of unknown charset": `<?xml version="1.0" encoding="x-invented"?><a>Méro</a>`,
	} {
		var got string
		if err := NewDecoder([]byte(text)).Decode(&got); err != nil || got != "Méro" {
			t.Errorf("%s: %q, %v", name, got, err)
		}
	}
}
