package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"

	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/nodes"
	"github.com/makearr/Solarr/internal/platform/mediatool"
	"github.com/makearr/Solarr/internal/service/transcoder"
)

// registry makes an empty call of each kind; it is the one list of what can be sent to a node.
var registry = map[nodes.Kind]func() Call{
	nodes.KindScanSweep:        func() Call { return &Sweep{} },
	nodes.KindScanDirectory:    func() Call { return &ReadDirectory{} },
	nodes.KindTagsRead:         func() Call { return &ReadTags{} },
	nodes.KindTagsWrite:        func() Call { return &WriteTags{} },
	nodes.KindAudioStreamMD5:   func() Call { return &AudioStreamMD5{} },
	nodes.KindPCMMD5:           func() Call { return &PCMMD5{} },
	nodes.KindAudioDecode:      func() Call { return &DecodeAudio{} },
	nodes.KindAudioMeanVolume:  func() Call { return &MeanVolume{} },
	nodes.KindAudioFingerprint: func() Call { return &Fingerprint{} },
	nodes.KindAcousticPrint:    func() Call { return &AudioFingerprint{} },
	nodes.KindFileHash:         func() Call { return &OSHash{} },
	nodes.KindFileCopy:         func() Call { return &Copy{} },
	nodes.KindEmbeddedPicture:  func() Call { return &EmbeddedPicture{} },
	nodes.KindPictureHash:      func() Call { return &PerceptualHash{} },
	nodes.KindVideoPictures:    func() Call { return &HashAndPreview{} },
	nodes.KindStashPhash:       func() Call { return &StashPhash{} },
	nodes.KindDecodeTail:       func() Call { return &DecodeTail{} },
	nodes.KindSubtitleTiming:   func() Call { return &SubtitleTiming{} },
	nodes.KindComicPages:       func() Call { return &ComicPages{} },
	nodes.KindTranscodeProduce: func() Call { return &Transcode{} },
}

// Kinds is every kind a node can be given.
func Kinds() []nodes.Kind {
	out := make([]nodes.Kind, 0, len(registry))
	for kind := range registry {
		out = append(out, kind)
	}
	return out
}

// Encode is the call as a node receives it.
func Encode(call Call) ([]byte, error) { return json.Marshal(call) }

// Decode is the call a node received.
func Decode(kind nodes.Kind, data []byte) (Call, error) {
	build, known := registry[kind]
	if !known {
		return nil, fmt.Errorf("runner: unknown kind %q", kind)
	}
	call := build()
	if err := json.Unmarshal(data, call); err != nil {
		return nil, fmt.Errorf("runner: %s: %w", kind, err)
	}
	return call, nil
}

// EncodeAnswer is what Run filled in, to send back.
func EncodeAnswer(call Call) ([]byte, error) { return json.Marshal(call.answer()) }

// Accept fills the asking side's call with a node's answer.
func Accept(call Call, data []byte) error {
	var parts []json.RawMessage
	if err := json.Unmarshal(data, &parts); err != nil {
		return fmt.Errorf("runner: %s answer: %w", call.Kind(), err)
	}
	into := call.answer()
	if len(parts) != len(into) {
		return fmt.Errorf("runner: %s answer has %d values, want %d", call.Kind(), len(parts), len(into))
	}
	for index, value := range into {
		if err := json.Unmarshal(parts[index], value); err != nil {
			return fmt.Errorf("runner: %s answer: %w", call.Kind(), err)
		}
	}
	return nil
}

// Part is one piece of a call that answers as it goes.
type Part struct {
	Name string          `json:"name"`
	Data json.RawMessage `json:"data"`
}

func part(name string, value any) (Part, error) {
	data, err := json.Marshal(value)
	return Part{Name: name, Data: data}, err
}

// Streamer is a call that hands pieces to its caller while it runs.
type Streamer interface {
	Call
	// Relay points the call's callbacks at send, where it runs for another machine.
	Relay(send func(context.Context, Part) error)
	// Take applies one piece on the asking machine.
	Take(ctx context.Context, piece Part) error
}

// Attachment is an input file of the asking machine that a node needs a copy of; Path is rewritten to the copy.
type Attachment struct {
	Name string
	Path *string
}

// Blob is bytes of the answer that travel beside it.
type Blob struct {
	Name string
	Data *[]byte
}

// Attaching is a call with input files beside those it names by ref.
type Attaching interface{ Attachments() []Attachment }

// Blobbing is a call whose answer carries large bytes.
type Blobbing interface{ Blobs() []Blob }

// Referring is a call that reads the files of these refs, which a node without the folder can be sent.
type Referring interface{ Inputs() []nodes.Ref }

// Walking is a call that lists a root folder, where an empty answer means the files are gone.
type Walking interface{ Walks() int64 }

// Producing is a call that leaves a file below a root; a node without the folder sends it back.
type Producing interface {
	// Produced is the file the run wrote; false when it wrote none.
	Produced() (nodes.Ref, bool)
	// Accepts says whether a node may send the file at ref for this call.
	Accepts(ref nodes.Ref) bool
}

// Progressing is a call that counts its own work.
type Progressing interface {
	SetProgress(progress *jobs.Progress)
	JobProgress() *jobs.Progress
}

// sentinels are the errors a caller tells apart, so they survive the wire.
var sentinels = []struct {
	code string
	err  error
}{
	{"no_embedded_picture", mediatool.ErrNoEmbeddedPicture},
	{"no_frames", mediatool.ErrNoFrames},
	{"no_duration", mediatool.ErrNoDuration},
	{"tail_undecided", mediatool.ErrTailUndecided},
	{"unreadable_storage", mediatool.ErrUnreadableStorage},
	{"tool_missing", mediatool.ErrToolMissing},
	{"not_exist", fs.ErrNotExist},
	{"permission", fs.ErrPermission},
	{"canceled", context.Canceled},
	{"deadline", context.DeadlineExceeded},
	{"outside_root", nodes.ErrOutsideRoot},
	{"unmapped", nodes.ErrUnmapped},
	{"interrupted", nodes.ErrLost},
	{"unseen", nodes.ErrUnseen},
	{"not_here", errNotHere},
	{"engine_unavailable", transcoder.ErrEngineUnavailable},
}

// Fault is an error on the wire.
type Fault struct {
	Message string   `json:"message"`
	Codes   []string `json:"codes,omitempty"`
}

// FaultOf is nil for no error.
func FaultOf(err error) *Fault {
	if err == nil {
		return nil
	}
	fault := &Fault{Message: err.Error()}
	for _, one := range sentinels {
		if errors.Is(err, one.err) {
			fault.Codes = append(fault.Codes, one.code)
		}
	}
	return fault
}

// Err is the error again: it says the same and matches the same sentinels.
func (f *Fault) Err() error {
	if f == nil {
		return nil
	}
	out := &faultError{message: f.Message}
	for _, code := range f.Codes {
		for _, one := range sentinels {
			if one.code == code {
				out.is = append(out.is, one.err)
			}
		}
	}
	return out
}

type faultError struct {
	message string
	is      []error
}

func (e *faultError) Error() string   { return e.message }
func (e *faultError) Unwrap() []error { return e.is }

// faulty is a list whose items each carry an error, which encoding/json cannot send by itself.
type faulty[T any] struct {
	list *[]T
	err  func(*T) *error
}

type faultyItem[T any] struct {
	Item  T
	Fault *Fault `json:",omitempty"`
}

// MarshalJSON implements json.Marshaler.
func (f *faulty[T]) MarshalJSON() ([]byte, error) {
	items := make([]faultyItem[T], len(*f.list))
	for index, item := range *f.list {
		held := f.err(&item)
		items[index].Fault = FaultOf(*held)
		*held = nil
		items[index].Item = item
	}
	return json.Marshal(items)
}

// UnmarshalJSON implements json.Unmarshaler.
func (f *faulty[T]) UnmarshalJSON(data []byte) error {
	var items []faultyItem[T]
	if err := json.Unmarshal(data, &items); err != nil {
		return err
	}
	out := make([]T, len(items))
	for index, item := range items {
		out[index] = item.Item
		*f.err(&out[index]) = item.Fault.Err()
	}
	*f.list = out
	return nil
}
