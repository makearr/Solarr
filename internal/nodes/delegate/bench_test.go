package delegate_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/makearr/Solarr/internal/nodes"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

// What the broker adds to a tag read of one batch, the tool itself answering at once.
func BenchmarkReadTags(b *testing.B) {
	names := make([]string, 200)
	for index := range names {
		names[index] = fmt.Sprintf("/music/artist/album/%03d.flac", index)
	}
	local := mediatool.New(echo{}, 4)
	delegated := newSeam(&taken{}, nodes.Groups...).Tool(local)
	for name, tool := range map[string]mediatool.Tool{"direct": local, "broker": delegated} {
		b.Run(name, func(b *testing.B) {
			for b.Loop() {
				if _, err := tool.ReadTags(context.Background(), names); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
