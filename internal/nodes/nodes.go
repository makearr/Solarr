// Package nodes hands delegable work, errands, to the machines that can do it; the built-in node is this instance.
package nodes

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
)

// Protocol is the wire version shared by the node and federation calls; an unequal number is refused.
const Protocol = 1

// NewID is a random version 4 UUID, the identity of one instance.
func NewID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("nodes: instance id: %w", err)
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	s := hex.EncodeToString(b[:])
	return s[:8] + "-" + s[8:12] + "-" + s[12:16] + "-" + s[16:20] + "-" + s[20:], nil
}

// Group is one of the switches a node has for the kinds of work it takes.
type Group string

// The groups.
const (
	GroupScan        Group = "scan"
	GroupProbe       Group = "probe"
	GroupPictures    Group = "pictures"
	GroupFingerprint Group = "fingerprint"
	GroupTranscode   Group = "transcode"
	GroupFiles       Group = "files"
)

// Groups is every group, in the order the screens show them.
var Groups = []Group{GroupScan, GroupProbe, GroupPictures, GroupFingerprint, GroupTranscode, GroupFiles}

// Kind is what an errand does; there is one kind per delegated operation, not per job.
type Kind string

// The kinds.
const (
	KindScanSweep        Kind = "scan.sweep"
	KindTagsRead         Kind = "tags.read"
	KindTagsWrite        Kind = "tags.write"
	KindAudioStreamMD5   Kind = "audio.stream_md5"
	KindPCMMD5           Kind = "audio.pcm_md5"
	KindAudioDecode      Kind = "audio.decode"
	KindAudioMeanVolume  Kind = "audio.mean_volume"
	KindAudioFingerprint Kind = "audio.fingerprint"
	KindAcousticPrint    Kind = "audio.acoustic_print"
	KindFileHash         Kind = "file.hash"
	KindFileCopy         Kind = "file.copy"
	KindEmbeddedPicture  Kind = "picture.embedded"
	KindPictureHash      Kind = "video.hash"
	KindVideoPictures    Kind = "video.pictures"
	KindStashPhash       Kind = "video.stash_phash"
	KindDecodeTail       Kind = "video.decode_tail"
	KindSubtitleTiming   Kind = "subtitle.timing"
	KindTranscodeProduce Kind = "transcode.produce"
	KindScanDirectory    Kind = "scan.directory"
	KindComicPages       Kind = "comic.pages"
)

// Work is what an errand does, in a form that can be sent to another machine.
type Work interface{ Kind() Kind }

// Ref names a file the way every node can find it: a root folder and a path below it, never an absolute path.
type Ref struct {
	Root int64  `json:"root_folder_id"`
	Rel  string `json:"rel_path"`
}

// Errand is one unit of delegated input/output or compute.
type Errand struct {
	// ID is deterministic from the caller, so a runner still holding it after a restart can be adopted.
	ID    string
	Kind  Kind
	Group Group
	Root  int64
	// Once stops the broker running it again after a lost runner: the caller re-issues it from what it has kept.
	Once bool
	// Also is a second root the errand needs, e.g. where a copy reads from; zero is none.
	Also int64
	// Lane is the transcode lane the errand takes; empty for every other kind.
	Lane string
	// LanesOn names the lanes a node could do the errand in, best first, where that depends on its hardware; nil is Lane anywhere.
	LanesOn    func(node int64) []string
	NeedsWrite bool
	// Transferable says the files can be sent to a node that lacks the folder.
	Transferable bool
	SizeBytes    int64
	Priority     int
	// PreferNode wins among nodes of equal priority; zero is none.
	PreferNode int64
	// Run does the errand on this machine and keeps the result in the caller's call.
	Run func(ctx context.Context) error
	// Work is the same call as a node receives it; nil keeps the errand on this machine.
	Work Work
	// Assigned is told which node got the errand, and in which lane, each time it is given to one.
	Assigned func(node int64, lane string)
	// place is what the caller's context restricted the errand to.
	place Place
	// refused are the nodes that did not see its files.
	refused []int64
}
