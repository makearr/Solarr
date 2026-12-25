package runner

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/makearr/Solarr/internal/nodes"
	"github.com/makearr/Solarr/internal/scanning/scan"
)

// Sweep walks a whole root folder; what it finds goes to Emit and the callbacks of Options as it goes.
type Sweep struct {
	Root    int64
	State   scan.State
	Options scan.Options
	Emit    func(context.Context, scan.Batch) error `json:"-"`
	Out     scan.Result

	// Cursor is the last directory the asking side took, where another runner carries on.
	Cursor string `json:"-"`
	// Handed counts the files the asking side took, whichever runners found them; Relayed says any came from a node.
	Handed  int  `json:"-"`
	Relayed bool `json:"-"`
	// part says files of the directory in hand were handed on, so its end must be handed on too.
	partly bool
}

// Kind is scan.sweep.
func (*Sweep) Kind() nodes.Kind { return nodes.KindScanSweep }

func (c *Sweep) answer() []any { return []any{&c.Out} }

// Run walks the root.
func (c *Sweep) Run(ctx context.Context, deps Deps) (err error) {
	root, err := rootPath(deps.Mapping, c.Root)
	if err != nil {
		return err
	}
	if deps.Walker == nil {
		return errNotHere
	}
	options := c.Options
	if deps.Writable != nil && !deps.Writable(c.Root) {
		options.RemoveStaleInFlight = false
	}
	c.Out, err = deps.Walker.Sweep(ctx, root, c.State, options, c.Emit)
	return err
}

type readPart struct {
	Directory string
	Listed    []string
}

type unreadablePart struct {
	Directory string
	Fault     *Fault
}

// Relay implements Streamer. Which files the asker wants is its own to decide, so the walk takes every one.
func (c *Sweep) Relay(send func(context.Context, Part) error) {
	relay := func(ctx context.Context, name string, value any) error {
		piece, err := part(name, value)
		if err != nil {
			return err
		}
		return send(ctx, piece)
	}
	c.Emit = func(ctx context.Context, batch scan.Batch) error { return relay(ctx, "batch", batch) }
	c.Options.Include = nil
	c.Options.OnDirectoryRead = func(ctx context.Context, directory string, listed []string) error {
		return relay(ctx, "read", readPart{directory, listed})
	}
	c.Options.OnPassed = func(ctx context.Context, directory string) error { return relay(ctx, "passed", directory) }
	c.Options.OnUnreadable = func(ctx context.Context, directory string, err error) error {
		return relay(ctx, "unreadable", unreadablePart{directory, FaultOf(err)})
	}
}

// Take implements Streamer: the asker's filter and callbacks are applied here.
func (c *Sweep) Take(ctx context.Context, piece Part) error {
	c.Relayed = true
	switch piece.Name {
	case "batch":
		var batch scan.Batch
		if err := json.Unmarshal(piece.Data, &batch); err != nil {
			return fmt.Errorf("runner: sweep batch: %w", err)
		}
		return c.take(ctx, batch)
	case "read":
		var read readPart
		if err := json.Unmarshal(piece.Data, &read); err != nil {
			return fmt.Errorf("runner: sweep directory: %w", err)
		}
		if c.Options.OnDirectoryRead == nil {
			return nil
		}
		return c.Options.OnDirectoryRead(ctx, read.Directory, read.Listed)
	case "passed":
		var directory string
		if err := json.Unmarshal(piece.Data, &directory); err != nil {
			return fmt.Errorf("runner: sweep passed: %w", err)
		}
		return c.passed(ctx, directory)
	case "unreadable":
		var skipped unreadablePart
		if err := json.Unmarshal(piece.Data, &skipped); err != nil {
			return fmt.Errorf("runner: sweep unreadable: %w", err)
		}
		if c.Options.OnUnreadable == nil {
			return skipped.Fault.Err()
		}
		return c.Options.OnUnreadable(ctx, skipped.Directory, skipped.Fault.Err())
	}
	return fmt.Errorf("runner: unknown sweep part %q", piece.Name)
}

func (c *Sweep) passed(ctx context.Context, directory string) error {
	c.Cursor = directory
	if c.Options.OnPassed == nil {
		return nil
	}
	return c.Options.OnPassed(ctx, directory)
}

func (c *Sweep) take(ctx context.Context, batch scan.Batch) error {
	batch.Files = included(batch.Files, c.Options.Include)
	// A directory nothing is wanted from is passed, as a walk that filtered it itself would do.
	if len(batch.Files) == 0 && !c.partly {
		if batch.Partial {
			return nil
		}
		return c.passed(ctx, batch.Directory)
	}
	c.partly = batch.Partial
	if err := c.Emit(ctx, batch); err != nil {
		return err
	}
	c.Handed += len(batch.Files)
	if !batch.Partial {
		c.Cursor = batch.Directory
	}
	return nil
}

func included(files []scan.Found, include func(string) bool) []scan.Found {
	if include == nil {
		return files
	}
	var kept []scan.Found
	for _, file := range files {
		if include(file.RelPath) {
			kept = append(kept, file)
		}
	}
	return kept
}

// ReadDirectory lists one directory of a root folder.
type ReadDirectory struct {
	Root int64
	// Relative is the directory below the root, "" for the root itself.
	Relative string
	Include  func(relPath string) bool `json:"-"`
	Out      scan.Batch
}

// Walks implements Walking.
func (c *Sweep) Walks() int64 { return c.Root }

// Walks implements Walking.
func (c *ReadDirectory) Walks() int64 { return c.Root }

// Kind is scan.directory.
func (*ReadDirectory) Kind() nodes.Kind { return nodes.KindScanDirectory }

func (c *ReadDirectory) answer() []any { return []any{&c.Out} }

// Run lists it.
func (c *ReadDirectory) Run(ctx context.Context, deps Deps) (err error) {
	root, err := rootPath(deps.Mapping, c.Root)
	if err != nil {
		return err
	}
	if deps.Walker == nil {
		return errNotHere
	}
	if c.Relative != "" {
		if _, err := deps.Mapping.Path(nodes.Ref{Root: c.Root, Rel: c.Relative}); err != nil {
			return err
		}
	}
	c.Out, err = deps.Walker.Directory(ctx, root, c.Relative, c.Include)
	return err
}

// Filter applies the asker's choice of files to an answer made without it.
func (c *ReadDirectory) Filter() { c.Out.Files = included(c.Out.Files, c.Include) }
