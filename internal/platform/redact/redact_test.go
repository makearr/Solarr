package redact_test

import (
	"testing"

	"github.com/makearr/Solarr/internal/platform/redact"
)

func TestLine(t *testing.T) {
	redactor := redact.New([]string{"hunter two", "abc", "zzzz"}, false)
	for in, want := range map[string]string{
		"password hunter two refused": "password <redacted> refused",
		"q=hunter+two":                "q=<redacted>",
		"short abc stays":             "short abc stays",
		"get https://user:pw@tracker.invalid/a/k3/announce x": "get https://tracker.invalid/<redacted> x",
		"get http://10.0.0.2:8080":                            "get http://10.0.0.2:8080",
		"at http://host.invalid:1/api?apikey=1234":            "at http://host.invalid:1/<redacted>",
		"apikey=12ab x":                        "apikey=<redacted> x",
		`"api_key": "12ab"`:                    `"api_key": <redacted>`,
		"X-Api-Key: 12ab":                      "X-Api-Key: <redacted>",
		"setup_code=ABCD-EF":                   "setup_code=<redacted>",
		"Authorization: Bearer abcd.efgh.ijkl": "Authorization: <redacted>",
		"sent Bearer abcd.efgh.ijkl":           "sent Bearer <redacted>",
		"mail a.b@host.invalid":                "mail <email>",
		"token 0123456789abcdef0123456789":     "token <redacted>",
		"a-very-long-name-made-of-words-only":  "a-very-long-name-made-of-words-only",
		"from 203.0.113.9 and 192.168.1.4":     "from <public address> and 192.168.1.4",
		"from 2001:db8:0:0:0:0:0:1":            "from <public address>",
		"open /music/a.flac":                   "open /music/a.flac",
	} {
		if got := redactor.Line(in); got != want {
			t.Errorf("Line(%q) = %q, want %q", in, got, want)
		}
	}
	hiding := redact.New(nil, true)
	for in, want := range map[string]string{
		"open /music/a.flac: denied": "open <path> denied",
		`path=C:\music\a`:            "path=<path>",
		"3/4 of them":                "3/4 of them",
	} {
		if got := hiding.Line(in); got != want {
			t.Errorf("Line(%q) = %q, want %q", in, got, want)
		}
	}
}
