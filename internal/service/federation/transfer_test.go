package federation

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/instancelink"
)

// cutting gives at most limit bytes before the connection breaks.
type cutting struct {
	content string
	limit   int
	asked   []int64
}

func (c *cutting) open(_ context.Context, from int64) (instancelink.Incoming, error) {
	c.asked = append(c.asked, from)
	rest := c.content[from:]
	if c.limit > 0 && len(rest) > c.limit {
		rest = rest[:c.limit]
	}
	return instancelink.Incoming{Body: io.NopCloser(strings.NewReader(rest)), Size: int64(len(c.content))}, nil
}

func wholeHash(fsys fsx.FS, path string, _ int64) (string, error) {
	file, err := fsys.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = file.Close() }()
	data, err := io.ReadAll(file)
	return string(data), err
}

func TestDownload_CarriesOnAndChecksWhatArrived(t *testing.T) {
	fsys := fsx.NewMem(clock.NewFakeAtEpoch())
	if err := fsys.MkdirAll("/staging", 0o755); err != nil {
		t.Fatal(err)
	}
	peer := &cutting{content: "a whole film", limit: 5}
	want := Receipt{Size: 12, QuickHash: "a whole film"}
	for range 2 {
		if err := Download(t.Context(), fsys, peer.open, "/staging/f.mkv", want, wholeHash); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatalf("a cut transfer: %v", err)
		}
	}
	if err := Download(t.Context(), fsys, peer.open, "/staging/f.mkv", want, wholeHash); err != nil {
		t.Fatal(err)
	}
	if got, err := wholeHash(fsys, "/staging/f.mkv", 12); err != nil || got != "a whole film" {
		t.Fatalf("received %q, %v", got, err)
	}
	if len(peer.asked) != 3 || peer.asked[1] != 5 || peer.asked[2] != 10 {
		t.Errorf("asked from %v", peer.asked)
	}

	other := &cutting{content: "not the film"}
	if err := Download(t.Context(), fsys, other.open, "/staging/g.mkv", want, wholeHash); !errors.Is(err, ErrDamaged) {
		t.Fatalf("other content: %v", err)
	}
	for _, path := range []string{"/staging/g.mkv", "/staging/g.mkv.part"} {
		if _, err := fsys.Stat(path); err == nil {
			t.Errorf("%s was left", path)
		}
	}
}
