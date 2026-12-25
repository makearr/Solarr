package runner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/nodes"
	"github.com/makearr/Solarr/internal/platform/mediatool"
	"github.com/makearr/Solarr/internal/scanning/scan"
)

// fill gives every field of an answer a value; a field that could not travel fails the test.
func fill(t *testing.T, value reflect.Value, path string) {
	t.Helper()
	switch value.Kind() {
	case reflect.String:
		value.SetString("x")
	case reflect.Bool:
		value.SetBool(true)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		value.SetInt(7)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		// Past what a float holds: a number must not travel as one.
		value.SetUint(1<<63 + 3)
		if value.Type().Bits() < 64 {
			value.SetUint(3)
		}
	case reflect.Float32, reflect.Float64:
		value.SetFloat(1.5)
	case reflect.Slice:
		value.Set(reflect.MakeSlice(value.Type(), 1, 1))
		fill(t, value.Index(0), path+"[0]")
	case reflect.Array:
		for index := range value.Len() {
			fill(t, value.Index(index), path)
		}
	case reflect.Map:
		key, element := reflect.New(value.Type().Key()).Elem(), reflect.New(value.Type().Elem()).Elem()
		fill(t, key, path)
		fill(t, element, path)
		value.Set(reflect.MakeMap(value.Type()))
		value.SetMapIndex(key, element)
	case reflect.Pointer:
		value.Set(reflect.New(value.Type().Elem()))
		fill(t, value.Elem(), path)
	case reflect.Interface:
		value.Set(reflect.ValueOf(fmt.Errorf("broken: %w", fs.ErrNotExist)))
	case reflect.Struct:
		if value.Type() == reflect.TypeFor[time.Time]() {
			value.Set(reflect.ValueOf(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)))
			return
		}
		for index := range value.NumField() {
			field := value.Type().Field(index)
			if !field.IsExported() || field.Tag.Get("json") == "-" {
				t.Errorf("%s.%s would be lost on the way back", path, field.Name)
				continue
			}
			fill(t, value.Field(index), path+"."+field.Name)
		}
	default:
		t.Errorf("%s: a %s cannot travel", path, value.Kind())
	}
}

// Every kind is sent and answered whole.
func TestWire_EveryKindAnswersWhole(t *testing.T) {
	for _, kind := range Kinds() {
		made := registry[kind]()
		if made.Kind() != kind {
			t.Errorf("%s makes a %s", kind, made.Kind())
		}
		request, err := Encode(made)
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		there, err := Decode(kind, request)
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		for index, into := range there.answer() {
			if held, ok := into.(*faulty[mediatool.Probe]); ok {
				fill(t, reflect.ValueOf(held.list).Elem(), string(kind))
			} else if held, ok := into.(*faulty[mediatool.Fingerprint]); ok {
				fill(t, reflect.ValueOf(held.list).Elem(), string(kind))
			} else if held, ok := into.(*faulty[mediatool.TagResult]); ok {
				fill(t, reflect.ValueOf(held.list).Elem(), string(kind))
			} else {
				fill(t, reflect.ValueOf(into).Elem(), fmt.Sprintf("%s#%d", kind, index))
			}
		}
		answer, err := EncodeAnswer(there)
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		back := registry[kind]()
		if err := Accept(back, answer); err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		again, err := EncodeAnswer(back)
		if err != nil || !bytes.Equal(answer, again) {
			t.Errorf("%s came back as %s, sent %s (%v)", kind, again, answer, err)
		}
	}
}

func TestWire_ErrorsKeepWhatTheyAre(t *testing.T) {
	call := &ReadTags{Out: []mediatool.Probe{{Path: "a", Err: fmt.Errorf("a: %w", mediatool.ErrNoFrames)}, {Path: "b"}}}
	answer, err := EncodeAnswer(call)
	if err != nil {
		t.Fatal(err)
	}
	back := &ReadTags{}
	if err := Accept(back, answer); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(back.Out[0].Err, mediatool.ErrNoFrames) || back.Out[0].Err.Error() != "a: "+mediatool.ErrNoFrames.Error() || back.Out[1].Err != nil {
		t.Errorf("out = %+v", back.Out)
	}
	lost := FaultOf(fmt.Errorf("shutting down: %w", nodes.ErrLost)).Err()
	if !errors.Is(lost, nodes.ErrLost) || errors.Is(lost, fs.ErrNotExist) || FaultOf(nil).Err() != nil {
		t.Errorf("lost = %v", lost)
	}
}

// What a node's walk hands on, filtered and passed on the asking side as a walk that filtered itself would.
func TestSweep_TakeFiltersAndKeepsItsPlace(t *testing.T) {
	var log []string
	call := &Sweep{
		Emit: func(_ context.Context, batch scan.Batch) error {
			log = append(log, fmt.Sprintf("batch %s %d %t", batch.Directory, len(batch.Files), batch.Partial))
			return nil
		},
		Options: scan.Options{
			Include:  func(name string) bool { return name[len(name)-1] == 'v' },
			OnPassed: func(_ context.Context, directory string) error { log = append(log, "passed "+directory); return nil },
		},
	}
	node := &Sweep{}
	node.Relay(func(ctx context.Context, piece Part) error { return call.Take(ctx, piece) })
	for _, batch := range []scan.Batch{
		{Directory: "a", Files: []scan.Found{{RelPath: "a/1.nfo"}}},
		{Directory: "b", Files: []scan.Found{{RelPath: "b/1.mkv"}}, Partial: true},
		{Directory: "b", Files: []scan.Found{{RelPath: "b/2.nfo"}}},
		{Directory: "c", Files: []scan.Found{{RelPath: "c/1.nfo"}}, Partial: true},
		{Directory: "c", Files: []scan.Found{{RelPath: "c/2.mkv"}}, Partial: true},
	} {
		if err := node.Emit(t.Context(), batch); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{"passed a", "batch b 1 true", "batch b 0 false", "batch c 1 true"}
	if !slices.Equal(log, want) || call.Cursor != "b" || call.Handed != 2 || !call.Relayed {
		t.Errorf("log = %q, cursor %q, handed %d", log, call.Cursor, call.Handed)
	}
}

func TestTranscode_AcceptsOnlyItsOwnOutput(t *testing.T) {
	call := &Transcode{Work: 2}
	call.Order.MediaObjectID = 5
	for ref, want := range map[nodes.Ref]bool{
		{Root: 2, Rel: "recycle-bin/.transcode/5.1.mkv"}:       true,
		{Root: 2, Rel: "recycle-bin/.transcode/55.1.mkv"}:      false,
		{Root: 1, Rel: "recycle-bin/.transcode/5.1.mkv"}:       false,
		{Root: 2, Rel: "recycle-bin/.transcode/x/5.1.mkv"}:     false,
		{Root: 2, Rel: "recycle-bin/.transcode/../../5.1.mkv"}: false,
	} {
		if got := call.Accepts(ref); got != want {
			t.Errorf("%+v accepted = %t", ref, got)
		}
	}
}
