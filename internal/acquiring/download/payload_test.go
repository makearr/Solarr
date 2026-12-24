package download_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/acquiring/download"
)

func bstr(s string) string { return fmt.Sprintf("%d:%s", len(s), s) }

func TestPayload(t *testing.T) {
	single := "d4:infod6:lengthi7e4:name" + bstr("Lantern.flac") + "ee"
	multi := "d4:infod5:filesld6:lengthi5e4:pathl" + bstr("CD1") + bstr("01.flac") + "eed6:lengthi6e4:pathl" + bstr("setup.exe") + "eee4:name" + bstr("Lantern") + "ee"
	tree := "d4:infod9:file treed" + bstr("CD1") + "d" + bstr("01.flac") + "d0:d6:lengthi9eeeee4:name" + bstr("Lantern") + "ee"
	nzb := `<?xml version="1.0" encoding="iso-8859-1"?><nzb xmlns="http://www.newzbin.com/DTD/2003/nzb">
		<file subject='Lantern [1/2] - "01 Quiet Orchard.flac" yEnc (1/2)'><segments><segment bytes="10" number="1">a</segment><segment bytes="11" number="2">b</segment></segments></file>
		<file subject='"cover.jpg" yEnc (1/1)'><segments><segment bytes="3" number="1">c</segment></segments></file></nzb>`
	for name, each := range map[string]struct {
		protocol, release string
		want              []download.PayloadFile
		complete          bool
	}{
		"one file":       {"torrent", single, []download.PayloadFile{{Path: "Lantern.flac", Size: 7}}, true},
		"file list":      {"torrent", multi, []download.PayloadFile{{Path: "CD1/01.flac", Size: 5}, {Path: "setup.exe", Size: 6}}, true},
		"v2 file tree":   {"torrent", tree, []download.PayloadFile{{Path: "CD1/01.flac", Size: 9}}, true},
		"magnet":         {"torrent", "magnet:?xt=urn:btih:0123456789012345678901234567890123456789", nil, false},
		"broken torrent": {"torrent", "d4:infod5:filesli", nil, false},
		"nzb":            {"usenet", nzb, []download.PayloadFile{{Path: "01 Quiet Orchard.flac", Size: 21}, {Path: "cover.jpg", Size: 3}}, true},
		"nzb with an unquoted subject": {"usenet", `<nzb><file subject="Lantern yEnc"><segments/></file><file subject='"a.exe"'/></nzb>`,
			[]download.PayloadFile{{Path: "a.exe"}}, false},
		"no nzb":          {"usenet", "<html>", nil, false},
		"empty nzb":       {"usenet", "<nzb></nzb>", nil, false},
		"other protocol":  {"ddl", single, nil, false},
		"a path too long": {"torrent", "d4:infod5:filesld4:pathl" + bstr(strings.Repeat("a", 2000)) + "eeeee", nil, false},
	} {
		files, complete := download.Payload(each.protocol, []byte(each.release))
		if !slices.Equal(files, each.want) || complete != each.complete {
			t.Errorf("%s: %+v %v, want %+v %v", name, files, complete, each.want, each.complete)
		}
	}
}

func TestPayload_AListTooLongIsNotRead(t *testing.T) {
	long, deep := strings.Repeat("a", 600), "d0:de"
	var tree strings.Builder
	for i := range 20001 {
		tree.WriteString(bstr(fmt.Sprintf("%05d", i)) + "d0:dee")
	}
	for name, each := range map[string]struct{ protocol, release string }{
		"v1 list":   {"torrent", "d4:infod5:filesl" + strings.Repeat("d4:pathl1:aee", 20001) + "eee"},
		"v2 tree":   {"torrent", "d4:infod9:file treed" + tree.String() + "eee"},
		"v2 path":   {"torrent", "d4:infod9:file treed" + bstr(long) + "d" + bstr(long) + deep + "eeeee"},
		"one name":  {"torrent", "d4:infod4:name" + bstr(long+long) + "ee"},
		"no path":   {"torrent", "d4:infod5:filesld6:lengthi1eeeee"},
		"nzb files": {"usenet", "<nzb>" + strings.Repeat(`<file subject='"a.flac"'/>`, 20001) + "</nzb>"},
	} {
		if files, complete := download.Payload(each.protocol, []byte(each.release)); files != nil || complete {
			t.Errorf("%s: %d files, %v", name, len(files), complete)
		}
	}
}

func FuzzPayload(f *testing.F) {
	f.Add("d4:infod5:filesld6:lengthi5e4:pathl3:CD1eeee4:name1:aee")
	f.Add("d4:infod9:file treed0:d6:lengthi1eeeee")
	f.Add(`<nzb><file subject='"a.flac"'><segments><segment bytes="1">x</segment></segments></file></nzb>`)
	f.Fuzz(func(_ *testing.T, release string) {
		download.Payload("torrent", []byte(release))
		download.Payload("usenet", []byte(release))
	})
}
