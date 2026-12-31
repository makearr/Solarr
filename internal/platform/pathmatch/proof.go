package pathmatch

import (
	"crypto/rand"
	"io"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

// Proof is a file the owner of a root folder has just written in it; only the same folder shows it, a copy never does.
type Proof struct {
	Name    string `json:"name"`
	Content string `json:"content"`
}

const (
	proofPrefix = ".solarr-same-folder-"
	// ProofLife is how long a proof stays, more than the longest search for the folders takes.
	ProofLife = 15 * time.Minute
	// proofTries and proofSettle allow a network share to show a file that was written a moment ago.
	proofTries  = 3
	proofSettle = time.Second
)

// Prover writes proofs into folders of this machine.
type Prover struct {
	FS    fsx.FS
	Clock clock.Clock
	// BinDir is the folder inside a root no scan reads.
	BinDir string
}

// Write makes a fresh proof in root and removes it after ProofLife; those a stopped program left behind go first.
func (p Prover) Write(root string) (Proof, error) {
	folder := path.Join(root, p.BinDir)
	if err := p.FS.MkdirAll(folder, 0o755); err != nil {
		return Proof{}, err
	}
	p.sweep(folder)
	proof := Proof{Content: rand.Text()}
	base := proofPrefix + strconv.FormatInt(p.Clock.Now().Unix(), 10) + "-" + rand.Text()
	proof.Name = path.Join(p.BinDir, base)
	file, err := p.FS.Create(path.Join(folder, base))
	if err != nil {
		return Proof{}, err
	}
	_, err = io.WriteString(file, proof.Content)
	if closed := file.Close(); err == nil {
		err = closed
	}
	if err != nil {
		_ = p.FS.Remove(path.Join(folder, base))
		return Proof{}, err
	}
	timer := p.Clock.NewTimer(ProofLife)
	go func() {
		<-timer.C()
		_ = p.FS.Remove(path.Join(folder, base))
	}()
	return proof, nil
}

func (p Prover) sweep(folder string) {
	entries, err := p.FS.ReadDir(folder)
	if err != nil {
		return
	}
	for _, entry := range entries {
		rest, ours := strings.CutPrefix(entry.Name, proofPrefix)
		written, _, _ := strings.Cut(rest, "-")
		unix, err := strconv.ParseInt(written, 10, 64)
		if ours && err == nil && p.Clock.Since(time.Unix(unix, 0)) > ProofLife {
			_ = p.FS.Remove(path.Join(folder, entry.Name))
		}
	}
}

// Beside says whether the folder holding file shows the proof, which the same file under any mount or nesting does.
func Beside(fsys fsx.FS, file string, proof Proof, settle func(time.Duration)) bool {
	if proof.Name != path.Base(proof.Name) {
		return false
	}
	folders := []string{path.Dir(file)}
	// A link to the file elsewhere shows nothing where it lies, only where it points.
	if target, err := fsys.Resolve(file); err == nil && path.Dir(target) != folders[0] {
		folders = append(folders, path.Dir(target))
	}
	return len(provenOf(fsys, proof, folders, settle)) > 0
}

// Remove takes a proof back before its time.
func (p Prover) Remove(root string, proof Proof) {
	_ = p.FS.Remove(path.Join(root, proof.Name))
}

// shows says whether folder holds the proof. The name comes from another machine, so it may only name a proof inside.
func shows(fsys fsx.FS, folder string, proof Proof) bool {
	if path.IsAbs(proof.Name) || path.Clean(proof.Name) != proof.Name || strings.HasPrefix(proof.Name, "..") ||
		!strings.HasPrefix(path.Base(proof.Name), proofPrefix) || proof.Content == "" {
		return false
	}
	// Listing first makes a network share look again.
	if _, err := fsys.ReadDir(path.Join(folder, path.Dir(proof.Name))); err != nil {
		return false
	}
	file, err := fsys.Open(path.Join(folder, proof.Name))
	if err != nil {
		return false
	}
	defer func() { _ = file.Close() }()
	content, err := io.ReadAll(io.LimitReader(file, int64(len(proof.Content))+1))
	return err == nil && string(content) == proof.Content
}
