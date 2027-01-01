package music

import (
	"io/fs"
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

func TestWithSheets_FillsWhatTagsAndNamesLeaveOut(t *testing.T) {
	fsys := fsx.NewMem(clock.NewFakeAtEpoch())
	for name, content := range map[string]string{
		"/in/Set/rip.m3u": "#EXTINF:1,Invented Band - Opening\nzed.flac\n#EXTINF:1,Closing\nabc.flac\n",
		"/in/Set/all.sfv": "zed.flac 0A0B0C0D\n",
		"/in/Abc/rip.m3u": "abc.flac\nzed.flac\n",
	} {
		if err := fsys.MkdirAll(name[:len(name)-len("/rip.m3u")], fs.ModePerm); err != nil {
			t.Fatal(err)
		}
		writer, err := fsys.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = writer.Write([]byte(content))
		_ = writer.Close()
	}
	request := batch.Request{SourcePath: "/in", Units: []inspect.Unit{
		{Media: []inspect.File{{RelPath: "Set/Zed.flac"}, {RelPath: "Set/abc.flac"}}, Other: []inspect.File{{RelPath: "Set/rip.m3u"}, {RelPath: "Set/all.sfv"}}},
		{Media: []inspect.File{{RelPath: "Abc/zed.flac"}}, Other: []inspect.File{{RelPath: "Abc/rip.m3u"}}},
	}}
	probes := []mediatool.Probe{{}, {Tags: mediatool.Tags{"title": "Kept", "tracknumber": "7"}}, {}}
	Importer{config: ImporterConfig{FS: fsys}}.withSheets(request, probes)

	want := []mediatool.Tags{
		{"tracknumber": "1", "title": "Opening", "artist": "Invented Band"},
		{"title": "Kept", "tracknumber": "7"},
		// An alphabetical playlist says nothing of the order.
		{},
	}
	for index, probe := range probes {
		if !reflect.DeepEqual(probe.Tags, want[index]) {
			t.Errorf("file %d tags = %v, want %v", index, probe.Tags, want[index])
		}
	}
}
