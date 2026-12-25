package runner

import (
	"context"

	"github.com/makearr/Solarr/internal/nodes"
	"github.com/makearr/Solarr/internal/service/transcoder"
)

// ComicPages reads a comic archive's page facts.
type ComicPages struct {
	Ref nodes.Ref
	Out transcoder.ComicFacts
}

// Kind is comic.pages.
func (*ComicPages) Kind() nodes.Kind { return nodes.KindComicPages }

func (c *ComicPages) answer() []any { return []any{&c.Out} }

// Inputs implements Referring.
func (c *ComicPages) Inputs() []nodes.Ref { return []nodes.Ref{c.Ref} }

// Run reads them.
func (c *ComicPages) Run(ctx context.Context, deps Deps) error {
	if deps.Comics == nil {
		return errNotHere
	}
	return one(deps.Mapping, c.Ref, func(name string) (err error) {
		c.Out, err = deps.Comics.ProbeComic(ctx, name)
		return err
	})
}
