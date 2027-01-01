package unpack

import (
	"bytes"
	"context"
	"errors"
	"io"
	"path"
	"slices"

	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

// compareChunk is how much of two files is held at once while comparing them.
const compareChunk = 128 << 10

// DropDuplicates removes from folders the media files the source also holds loose, byte for byte, so none is imported
// twice; a folder left without media goes whole. skip are the source's files, relative to it, that are not loose.
func DropDuplicates(
	ctx context.Context, fsys fsx.FS, source string, skip, folders []string, media func(relPath string) bool,
) (int, error) {
	files, err := inspect.ListFiles(ctx, fsys, source, sizeFloor)
	if err != nil {
		return 0, err
	}
	loose := map[int64][]string{}
	for _, file := range files {
		if media(file.RelPath) && !slices.Contains(skip, file.RelPath) {
			loose[file.SizeBytes] = append(loose[file.SizeBytes], path.Join(source, file.RelPath))
		}
	}
	dropped := 0
	for _, folder := range folders {
		extracted, err := inspect.ListFiles(ctx, fsys, folder, sizeFloor)
		if err != nil {
			return dropped, err
		}
		kept, here := 0, 0
		for _, file := range extracted {
			if !media(file.RelPath) {
				continue
			}
			name := path.Join(folder, file.RelPath)
			same, err := anySame(ctx, fsys, name, loose[file.SizeBytes])
			if err != nil {
				return dropped, err
			}
			if !same {
				kept++
				continue
			}
			if err := fsys.Remove(name); err != nil {
				return dropped, err
			}
			here++
		}
		dropped += here
		if here > 0 && kept == 0 {
			if _, err := fsx.RemoveTree(fsys, folder); err != nil {
				return dropped, err
			}
		}
	}
	return dropped, nil
}

func anySame(ctx context.Context, fsys fsx.FS, name string, others []string) (bool, error) {
	for _, other := range others {
		same, err := sameContent(ctx, fsys, name, other)
		if err != nil || same {
			return same, err
		}
	}
	return false, nil
}

func sameContent(ctx context.Context, fsys fsx.FS, one, two string) (bool, error) {
	first, err := fsys.Open(one)
	if err != nil {
		return false, err
	}
	defer func() { _ = first.Close() }()
	second, err := fsys.Open(two)
	if err != nil {
		return false, err
	}
	defer func() { _ = second.Close() }()
	a, b := make([]byte, compareChunk), make([]byte, compareChunk)
	for {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		read, firstErr := io.ReadFull(first, a)
		other, secondErr := io.ReadFull(second, b)
		if !bytes.Equal(a[:read], b[:other]) {
			return false, nil
		}
		if ended(firstErr) || ended(secondErr) {
			return ended(firstErr) && ended(secondErr), nil
		}
		if err := errors.Join(firstErr, secondErr); err != nil {
			return false, err
		}
	}
}

func ended(err error) bool { return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) }
