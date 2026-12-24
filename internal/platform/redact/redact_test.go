package redact_test

import (
	"testing"

	"github.com/makearr/Solarr/internal/platform/redact"
)

func TestLine(t *testing.T) {
	redactor := redact.New(redact.Secrets{Known: []string{"hunter two", "abc", "zzzz"}}, false)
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
}

func TestUsernames(t *testing.T) {
	redactor := redact.New(redact.Secrets{
		Usernames: []string{"mira", "Music", "solarr", "admin"}, Words: []string{"music"},
	}, false)
	for in, want := range map[string]string{
		"login mira refused":        "login <redacted> refused",
		"user=mira.":                "user=<redacted>.",
		"miracle admiral mira2":     "miracle admiral mira2",
		"müller-mira mira_x émira":  "müller-<redacted> <redacted>_x émira",
		"solarr music Music admin":  "solarr music Music admin",
		"mira mira":                 "<redacted> <redacted>",
		"https://host.invalid/mira": "https://host.invalid/<redacted>",
	} {
		if got := redactor.Line(in); got != want {
			t.Errorf("Line(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPathsInFreeText(t *testing.T) {
	hiding := redact.New(redact.Secrets{Folders: []string{"/srv/my media/", "/", `D:\Films`}}, true)
	for in, want := range map[string]string{
		"open /music/a.flac: denied":                                       "open <path>: denied",
		"open /m/An Artist/An Album/01 x.flac: no such file":               "open <path>: no such file",
		"open /m/Band (Live) [2001]/It's Here.flac: denied":                "open <path>: denied",
		"import: open /m/A/Act: Two/01.flac: read /m/x y: broken":          "import: open <path>: broken",
		"read /m/a b: input/output error":                                  "read <path>: input/output error",
		"rename /m/a b /n/c d: cross-device link":                          "rename <path>: cross-device link",
		`open "/m/An \"Odd\" Name/1.flac": denied`:                         `open "<path>": denied`,
		`moved "/m/a b" to "/n/c d" today`:                                 `moved "<path>" to "<path>" today`,
		"cannot use /m/An Artist because it is gone":                       "cannot use <path>",
		"scan of relative/srv/my media/An Artist failed: gone":             "scan of relative<path>: gone",
		`open C:\Users\A Person\x.flac: denied`:                            "open <path>: denied",
		`open D:\Films\A Film: denied`:                                     "open <path>: denied",
		`open \\nas\share name\x: denied`:                                  "open <path>: denied",
		"list smb://nas.lan/music/An Artist/x y: denied":                   "list <path>: denied",
		"3/4 of them, a / b and/or c":                                      "3/4 of them, a / b and/or c",
		"get https://host.invalid/a then stop":                             "get https://host.invalid/<redacted> then stop",
		"goroutine 1:\n\t/m/An Artist/x.go:12 +0x1d\nmain.run()\n":         "goroutine 1:\n\t<path>\nmain.run()\n",
		"first /m/a b\nsecond: /m/c d: denied\nthird line stays as it was": "first <path>\nsecond: <path>: denied\nthird line stays as it was",
	} {
		if got := hiding.Text(in); got != want {
			t.Errorf("Text(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPathsInStructuredValues(t *testing.T) {
	hiding := redact.New(redact.Secrets{}, true)
	for in, want := range map[string]string{
		"path=/media/An Artist/An Album: Two/01 x.flac": "path=<path>",
		`path=C:\music\a b`:                             "path=<path>",
		"  path: /media/My Music":                       "  path: <path>",
		`  path: "/media/A: B c"`:                       `  path: "<path>"`,
		"  - '/media/It''s here'":                       "  - '<path>'",
		"  url: http://host.invalid:1":                  "  url: http://host.invalid:1",
		"  name: An Artist":                             "  name: An Artist",
	} {
		if got := hiding.Value(in); got != want {
			t.Errorf("Value(%q) = %q, want %q", in, got, want)
		}
	}
	if got := redact.New(redact.Secrets{}, false).Value("path=/m/a b"); got != "path=/m/a b" {
		t.Errorf("paths are kept unless asked: %q", got)
	}
}

func TestAttr(t *testing.T) {
	hiding := redact.New(redact.Secrets{Known: []string{"hunter2"}}, true)
	for in, want := range map[string]string{
		"path=An Artist/An Album: Two/01.flac":  "path=<path>",
		"import.target_folder=An Artist/x":      "import.target_folder=<path>",
		"file_id=17":                            "file_id=17",
		"release=seen at /m/a b: now":           "release=seen at <path>",
		"error=open /m/a b: permission denied":  "error=open <path>: permission denied",
		"panic=boom\n\t/src/a b/x.go:1\nmain()": "panic=boom\n\t<path>\nmain()",
		"api_key=hunter2":                       "api_key=<redacted>",
	} {
		if got := hiding.Attr(in); got != want {
			t.Errorf("Attr(%q) = %q, want %q", in, got, want)
		}
	}
	if got := redact.New(redact.Secrets{}, false).Attr("path=a/b"); got != "path=a/b" {
		t.Errorf("paths are kept unless asked: %q", got)
	}
}
