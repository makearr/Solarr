package delegate_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/nodes"
	"github.com/makearr/Solarr/internal/nodes/delegate"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

// echo answers every tool run with something derived from the file asked about.
type echo struct{}

func (echo) Lookup(string) error { return nil }

func (e echo) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	return e.RunInput(ctx, nil, name, args...)
}

func (echo) RunInput(_ context.Context, stdin []byte, _ string, args ...string) ([]byte, error) {
	var edits []struct {
		Path string `json:"path"`
	}
	for _, payload := range append([]string{string(stdin)}, args...) {
		if json.Unmarshal([]byte(payload), &edits) == nil && len(edits) > 0 {
			results := make([]map[string]any, len(edits))
			for index, edit := range edits {
				results[index] = map[string]any{"path": edit.Path, "changed": []string{path.Base(edit.Path)}}
			}
			return json.Marshal(results)
		}
	}
	for _, arg := range args {
		if strings.HasPrefix(arg, "/") {
			if slices.Contains(args, "md5") {
				return []byte("MD5=" + path.Base(arg)), nil
			}
			return fmt.Appendf(nil, `{"format":{"duration":"%d"},"duration":%d,"fingerprint":"%s"}`, len(arg), len(arg), path.Base(arg)), nil
		}
	}
	return nil, errors.New("echo: no file asked about")
}

// taken records the errands a node was given.
type taken struct {
	mu      sync.Mutex
	errands []string
}

func (t *taken) Run(ctx context.Context, errand nodes.Errand) error {
	t.mu.Lock()
	t.errands = append(t.errands, fmt.Sprintf("%s %s %d %t", errand.Kind, errand.Group, errand.Root, errand.NeedsWrite))
	t.mu.Unlock()
	return errand.Run(ctx)
}

func (t *taken) drain() []string {
	out := t.errands
	t.errands = nil
	slices.Sort(out)
	return out
}

func newSeam(node *taken, groups ...nodes.Group) delegate.Seam {
	on := map[nodes.Group]bool{}
	for _, group := range groups {
		on[group] = true
	}
	broker := nodes.NewBroker(func() []nodes.NodeState {
		return []nodes.NodeState{{ID: 1, Builtin: true, Online: true, Enabled: true, Groups: on}}
	}, func(int64) nodes.Runner { return node })
	return delegate.Seam{
		Broker: func() *nodes.Broker { return broker },
		Roots:  func() map[int64]string { return map[int64]string{7: "/music", 8: "/films"} },
	}
}

var asked = []string{"/music/a/one.flac", "/downloads/two.flac", "/films/three.mkv", "/music/four.flac"}

func TestTool_AnswersAsTheLocalToolDoes(t *testing.T) {
	ctx := context.Background()
	local := mediatool.New(echo{}, 2)
	node := &taken{}
	tool := newSeam(node, nodes.Groups...).Tool(local)

	wantProbes, err := local.ReadTags(ctx, asked)
	if err != nil {
		t.Fatal(err)
	}
	probes, err := tool.ReadTags(ctx, asked)
	if err != nil || !reflect.DeepEqual(probes, wantProbes) {
		t.Fatalf("ReadTags = %+v, %v, want %+v", probes, err, wantProbes)
	}
	if got, want := node.drain(), []string{"tags.read probe 7 false", "tags.read probe 8 false"}; !slices.Equal(got, want) {
		t.Errorf("errands = %q, want %q", got, want)
	}

	if _, err := tool.Scanning().ReadTags(ctx, asked[:1]); err != nil {
		t.Fatal(err)
	}
	if got, want := node.drain(), []string{"tags.read scan 7 false"}; !slices.Equal(got, want) {
		t.Errorf("scan errands = %q, want %q", got, want)
	}

	wantPrints, err := local.Fingerprint(ctx, asked)
	if err != nil {
		t.Fatal(err)
	}
	prints, err := tool.Fingerprint(ctx, asked)
	if err != nil || !reflect.DeepEqual(prints, wantPrints) {
		t.Fatalf("Fingerprint = %+v, %v, want %+v", prints, err, wantPrints)
	}
	node.drain()

	edits := make([]mediatool.TagEdit, len(asked))
	for index, name := range asked {
		edits[index] = mediatool.TagEdit{Path: name, Dry: index != 2}
	}
	wantResults, err := local.WriteTags(ctx, edits)
	if err != nil {
		t.Fatal(err)
	}
	results, err := tool.WriteTags(ctx, edits)
	if err != nil || !reflect.DeepEqual(results, wantResults) {
		t.Fatalf("WriteTags = %+v, %v, want %+v", results, err, wantResults)
	}
	// Only the errand that really writes asks for a writable root.
	if got, want := node.drain(), []string{"tags.write files 7 false", "tags.write files 8 true"}; !slices.Equal(got, want) {
		t.Errorf("write errands = %q, want %q", got, want)
	}

	sum, err := tool.AudioStreamMD5(ctx, "/music/a/one.flac")
	if err != nil || sum != "one.flac" {
		t.Fatalf("AudioStreamMD5 = %q, %v", sum, err)
	}
	if got, want := node.drain(), []string{"audio.stream_md5 files 7 false"}; !slices.Equal(got, want) {
		t.Errorf("hash errands = %q, want %q", got, want)
	}
	if sum, err := tool.AudioStreamMD5(ctx, "/downloads/two.flac"); err != nil || sum != "two.flac" || len(node.drain()) != 0 {
		t.Fatalf("a file under no root: %q, %v, must be read without an errand", sum, err)
	}
}

func TestTool_WithoutANodeForTheGroupNothingIsDecided(t *testing.T) {
	ctx := context.Background()
	tool := newSeam(&taken{}).Tool(mediatool.New(echo{}, 2))
	if _, err := tool.ReadTags(ctx, asked); !errors.Is(err, nodes.ErrNoRunner) {
		t.Errorf("ReadTags error = %v, want ErrNoRunner", err)
	}
	err := tool.DecodeTail(ctx, "/films/three.mkv", 0)
	if !errors.Is(err, mediatool.ErrTailUndecided) || !errors.Is(err, nodes.ErrNoRunner) {
		t.Errorf("DecodeTail error = %v, want an undecided tail", err)
	}
}

func TestSeam_WithoutABrokerEverythingRunsHere(t *testing.T) {
	ctx := context.Background()
	tool := delegate.Seam{}.Tool(mediatool.New(echo{}, 2))
	if sum, err := tool.AudioStreamMD5(ctx, "/music/a/one.flac"); err != nil || sum != "one.flac" {
		t.Fatalf("AudioStreamMD5 = %q, %v", sum, err)
	}
}

func TestTool_EveryReadOfOneFileIsAnErrandWithTheLocalAnswer(t *testing.T) {
	ctx := context.Background()
	local := mediatool.New(echo{}, 2)
	node := &taken{}
	tool := newSeam(node, nodes.Groups...).Tool(local)
	const film = "/films/three.mkv"

	type reads interface {
		PCMMD5(context.Context, string, int) (string, error)
		DecodeAudio(context.Context, string) (mediatool.DecodeReport, error)
		MeanVolume(context.Context, string, float64, float64, mediatool.Band, bool) (float64, error)
		AudioFingerprint(context.Context, string) (mediatool.AudioFingerprint, error)
		PerceptualHash(context.Context, string) (mediatool.VideoHash, error)
		HashAndPreview(context.Context, string, bool) (mediatool.VideoHash, mediatool.Preview, error)
		StashPhash(context.Context, string) (uint64, error)
		DecodeTail(context.Context, string, time.Duration) error
		EmbeddedPicture(context.Context, string) ([]byte, error)
	}
	answer := func(values ...any) string { return fmt.Sprintf("%+v", values) }
	cases := map[string]struct {
		errand string
		read   func(reads) string
	}{
		"pcm":     {"audio.pcm_md5 probe 8 false", func(r reads) string { return answer(r.PCMMD5(ctx, film, 24)) }},
		"decode":  {"audio.decode probe 8 false", func(r reads) string { return answer(r.DecodeAudio(ctx, film)) }},
		"volume":  {"audio.mean_volume probe 8 false", func(r reads) string { return answer(r.MeanVolume(ctx, film, 1, 2, mediatool.Band(0), true)) }},
		"print":   {"audio.acoustic_print fingerprint 8 false", func(r reads) string { return answer(r.AudioFingerprint(ctx, film)) }},
		"hash":    {"video.hash pictures 8 false", func(r reads) string { return answer(r.PerceptualHash(ctx, film)) }},
		"preview": {"video.pictures pictures 8 false", func(r reads) string { return answer(r.HashAndPreview(ctx, film, true)) }},
		"stash":   {"video.stash_phash pictures 8 false", func(r reads) string { return answer(r.StashPhash(ctx, film)) }},
		"tail":    {"video.decode_tail probe 8 false", func(r reads) string { return answer(r.DecodeTail(ctx, film, time.Minute)) }},
		"cover":   {"picture.embedded pictures 8 false", func(r reads) string { return answer(r.EmbeddedPicture(ctx, film)) }},
	}
	for name, one := range cases {
		want := one.read(local)
		if got := one.read(tool); got != want {
			t.Errorf("%s = %s, want %s", name, got, want)
		}
		if got := node.drain(); !slices.Equal(got, []string{one.errand}) {
			t.Errorf("%s errands = %q, want %q", name, got, one.errand)
		}
	}
}

func TestPlace_CopiesAcrossRootsAsOneWritingErrand(t *testing.T) {
	ctx := context.Background()
	node := &taken{}
	seam := newSeam(node, nodes.GroupFiles)
	var did []string
	place := delegate.Place(seam, func(_ context.Context, source, dest string, size int64, ladder []string) (string, error) {
		did = append(did, fmt.Sprint(source, " ", dest, " ", size, " ", ladder))
		return ladder[len(ladder)-1], nil
	})
	used, err := place(ctx, "/music/a.flac", "/films/b.flac", 9, []string{"reflink", "copy"})
	if err != nil || used != "copy" {
		t.Fatalf("place = %q, %v", used, err)
	}
	if got, want := node.drain(), []string{"file.copy files 8 true"}; !slices.Equal(got, want) {
		t.Errorf("errands = %q, want %q", got, want)
	}
	if _, err := place(ctx, "/downloads/a.flac", "/films/c.flac", 9, []string{"copy"}); err != nil || len(node.drain()) != 0 {
		t.Errorf("a source under no root must be copied here without an errand: %v", err)
	}
	want := []string{"/music/a.flac /films/b.flac 9 [reflink copy]", "/downloads/a.flac /films/c.flac 9 [copy]"}
	if !slices.Equal(did, want) {
		t.Errorf("copies = %q, want %q", did, want)
	}
}
