package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"strings"

	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/nodes"
	"github.com/makearr/Solarr/internal/platform/transcode"
	"github.com/makearr/Solarr/internal/service/transcoder"
)

// Transcode converts one file up to its checked result; Order carries no paths on the wire, they are the refs.
type Transcode struct {
	Source nodes.Ref
	// Work is the root whose recycle bin folder takes the result.
	Work  int64
	Order transcoder.Order
	// Engines are the asker's; empty leaves the choice to the machine that runs it.
	Engines []transcode.Accel `json:"-"`
	Hooks   transcoder.Hooks  `json:"-"`
	Out     transcoder.Product
	// Result is where the accepted output lies, below the work root.
	Result nodes.Ref
}

// Kind is transcode.produce.
func (*Transcode) Kind() nodes.Kind { return nodes.KindTranscodeProduce }

func (c *Transcode) answer() []any { return []any{&c.Out, &c.Result} }

// Inputs implements Referring.
func (c *Transcode) Inputs() []nodes.Ref { return []nodes.Ref{c.Source} }

// SetProgress implements Progressing.
func (c *Transcode) SetProgress(progress *jobs.Progress) { c.Hooks.Progress = progress }

// JobProgress implements Progressing.
func (c *Transcode) JobProgress() *jobs.Progress { return c.Hooks.Progress }

// Produced implements Producing.
func (c *Transcode) Produced() (nodes.Ref, bool) { return c.Result, c.Result.Rel != "" }

// Accepts implements Producing: only this item's output in the work folder.
func (c *Transcode) Accepts(ref nodes.Ref) bool {
	return ref.Root == c.Work && transcoder.OwnOutput(ref.Rel, c.Order.MediaObjectID)
}

// Run converts on this machine.
func (c *Transcode) Run(ctx context.Context, deps Deps) error {
	if deps.Convert == nil {
		return errNotHere
	}
	source, err := deps.Mapping.Path(c.Source)
	if err != nil {
		return err
	}
	work, err := rootPath(deps.Mapping, c.Work)
	if err != nil {
		return err
	}
	order := c.Order
	order.Source, order.WorkDir = source, work
	c.Out, err = deps.Convert(ctx, order, c.Engines, c.Hooks)
	if err != nil {
		return err
	}
	c.Result = nodes.Ref{}
	if c.Out.Output != "" {
		c.Result = nodes.Ref{Root: c.Work, Rel: strings.TrimPrefix(c.Out.Output, path.Clean(work)+"/")}
	}
	return nil
}

// Relay implements Streamer.
func (c *Transcode) Relay(send func(context.Context, Part) error) {
	c.Hooks.Laddered = func(ctx context.Context, state transcoder.ItemState) error {
		piece, err := part("laddered", state)
		if err != nil {
			return err
		}
		return send(ctx, piece)
	}
}

// Take implements Streamer.
func (c *Transcode) Take(ctx context.Context, piece Part) error {
	var state transcoder.ItemState
	if piece.Name != "laddered" {
		return fmt.Errorf("runner: unknown conversion part %q", piece.Name)
	}
	if err := json.Unmarshal(piece.Data, &state); err != nil {
		return fmt.Errorf("runner: conversion part: %w", err)
	}
	if c.Hooks.Laddered == nil {
		return nil
	}
	return c.Hooks.Laddered(ctx, state)
}
