package nodeagent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"path"
	"sync/atomic"
	"time"

	"github.com/makearr/Solarr/internal/api/apiclient/gen"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/nodes"
	"github.com/makearr/Solarr/internal/nodes/runner"
	"github.com/makearr/Solarr/internal/platform/instancelink"
)

// progressEvery is how often a running errand says how far it is; it also keeps the node's contact fresh.
const progressEvery = 10 * time.Second

// errInterrupted is a node stopping while it still had work.
var errInterrupted = errors.New("nodeagent: stopping")

// run is one errand under way.
type run struct {
	id string
	// cancel ends it without a word to the instance, interrupt asks for it to be handed on.
	cancel      context.CancelFunc
	interrupted atomic.Bool
	done        chan struct{}
}

func (r *run) interrupt() {
	r.interrupted.Store(true)
	r.cancel()
}

func (m *master) start(working context.Context, errand gen.NodeErrand) {
	ctx, cancel := context.WithCancel(working)
	one := &run{id: errand.Id, cancel: cancel, done: make(chan struct{})}
	m.mu.Lock()
	m.runs[errand.Token] = one
	m.mu.Unlock()
	go func() {
		defer func() {
			cancel()
			m.mu.Lock()
			delete(m.runs, errand.Token)
			m.mu.Unlock()
			close(one.done)
		}()
		m.work(ctx, working, one, errand)
	}()
}

// work runs one errand and delivers its answer.
func (m *master) work(ctx, working context.Context, one *run, errand gen.NodeErrand) {
	logger := m.agent.logger.With("master", m.name, "kind", errand.Kind, "errand", errand.Id)
	folder := path.Join(m.temp, errand.Token)
	defer func() {
		if err := removeAll(m.agent.config.FS, folder); err != nil {
			logger.Warn("work files not removed", "error", err)
		}
	}()

	release, err := m.agent.takeSlot(ctx, nodes.Kind(errand.Kind))
	var call runner.Call
	if err == nil {
		defer release()
		call, err = runner.Decode(nodes.Kind(errand.Kind), []byte(errand.Payload))
	}
	var answer []byte
	if err == nil {
		answer, err = m.execute(ctx, errand.Token, folder, call)
	}
	if ctx.Err() != nil {
		if one.interrupted.Load() {
			// The working context is still alive, so the instance hears of it and moves the work at once.
			short, stop := context.WithTimeout(working, 5*time.Second)
			defer stop()
			fault := gen.NodeFault{Message: errInterrupted.Error(), Codes: []string{"interrupted"}}
			if sendErr := m.calls.Result(short, errand.Token, gen.NodeResult{Error: &fault}); sendErr != nil {
				logger.Warn("the instance was not told of the interrupted work", "error", sendErr)
			}
		}
		return
	}
	result := gen.NodeResult{}
	if err != nil {
		fault := runner.FaultOf(err)
		codes := fault.Codes
		if codes == nil {
			codes = []string{}
		}
		result.Error = &gen.NodeFault{Message: fault.Message, Codes: codes}
	} else {
		text := string(answer)
		result.Answer = &text
	}
	err = m.retry(ctx, func() error { return m.calls.Result(ctx, errand.Token, result) })
	if errors.Is(err, instancelink.ErrConflict) {
		// Someone else does this now: what was produced for it must not stay.
		m.discard(call, logger.Warn)
		return
	}
	if err != nil && ctx.Err() == nil {
		logger.Error("the answer was not delivered", "error", err)
	}
}

// discard removes the file a refused conversion left in a folder both machines see.
func (m *master) discard(call runner.Call, warn func(string, ...any)) {
	producing, ok := call.(runner.Producing)
	if !ok {
		return
	}
	ref, wrote := producing.Produced()
	if !wrote || !producing.Accepts(ref) {
		return
	}
	name, err := nodes.Mapping{Roots: m.roots(), Resolve: m.agent.config.Resolve}.Path(ref)
	if err != nil {
		return
	}
	if err := m.agent.config.FS.Remove(name); err != nil {
		warn("refused output not removed", "error", err)
	}
}

func (m *master) roots() map[int64]string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return maps.Clone(m.mapping)
}

// execute fetches what the call needs and this machine lacks, runs it, and sends back the files it made.
func (m *master) execute(ctx context.Context, token, folder string, call runner.Call) ([]byte, error) {
	if err := m.agent.config.FS.MkdirAll(folder, 0o755); err != nil {
		return nil, err
	}
	roots := m.roots()
	sent, err := m.fetchInputs(ctx, token, folder, call, roots)
	if err != nil {
		return nil, err
	}
	if !m.sees(call, roots, sent) {
		return nil, nodes.ErrUnseen
	}
	if attaching, ok := call.(runner.Attaching); ok {
		for _, attachment := range attaching.Attachments() {
			target := path.Join(folder, attachment.Name+path.Ext(*attachment.Path))
			if err := m.fetch(ctx, token, attachment.Name, target); err != nil {
				return nil, err
			}
			*attachment.Path = target
		}
	}

	var progress *jobs.Progress
	if progressing, ok := call.(runner.Progressing); ok {
		progress = jobs.NewProgress(m.agent.config.Clock)
		progressing.SetProgress(progress)
	}
	defer m.reportProgress(ctx, token, progress)()

	ctx, abandon := context.WithCancel(ctx)
	defer abandon()
	if streamer, ok := call.(runner.Streamer); ok {
		sequence := 0
		streamer.Relay(func(ctx context.Context, piece runner.Part) error {
			if !m.sees(call, roots, sent) {
				return lostSight(nil)
			}
			body := gen.NodePart{Seq: sequence, Name: piece.Name, Data: string(piece.Data)}
			sequence++
			err := m.retry(ctx, func() error { return m.calls.Part(ctx, token, body) })
			if errors.Is(err, instancelink.ErrConflict) {
				abandon()
			}
			return err
		})
	}

	writable := func(root int64) bool {
		if sent[root] {
			return true
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		return m.writable[root]
	}
	mapping := nodes.Mapping{Roots: roots, Resolve: m.agent.config.Resolve}
	if err := call.Run(ctx, m.agent.config.Deps(mapping, writable)); err != nil {
		if ctx.Err() == nil && !m.sees(call, roots, sent) {
			err = lostSight(err)
		}
		return nil, err
	}
	// A listing that ended without an error may still be of a folder that emptied under it.
	if _, ok := call.(runner.Walking); ok && !m.sees(call, roots, sent) {
		return nil, lostSight(nil)
	}
	if err := m.sendOutputs(ctx, token, call, mapping, sent); err != nil {
		return nil, err
	}
	return runner.EncodeAnswer(call)
}

// fetchInputs copies the files of roots this machine does not have into the work folder, and maps those roots there.
func (m *master) fetchInputs(ctx context.Context, token, folder string, call runner.Call, roots map[int64]string) (map[int64]bool, error) {
	sent := map[int64]bool{}
	referring, ok := call.(runner.Referring)
	if !ok {
		return sent, nil
	}
	mirror := func(root int64) string { return path.Join(folder, "roots", fmt.Sprint(root)) }
	for index, ref := range referring.Inputs() {
		if _, here := roots[ref.Root]; here && !sent[ref.Root] {
			continue
		}
		// The mapping refuses a path that would leave the mirror.
		target, err := nodes.Mapping{Roots: map[int64]string{ref.Root: mirror(ref.Root)}}.Path(ref)
		if err != nil {
			return nil, err
		}
		if err := m.agent.config.FS.MkdirAll(path.Dir(target), 0o755); err != nil {
			return nil, err
		}
		if err := m.fetch(ctx, token, fmt.Sprintf("ref-%d", index), target); err != nil {
			return nil, err
		}
		roots[ref.Root], sent[ref.Root] = mirror(ref.Root), true
	}
	if conversion, ok := call.(*runner.Transcode); ok {
		if _, here := roots[conversion.Work]; !here {
			if err := m.agent.config.FS.MkdirAll(mirror(conversion.Work), 0o755); err != nil {
				return nil, err
			}
			roots[conversion.Work], sent[conversion.Work] = mirror(conversion.Work), true
		}
	}
	return sent, nil
}

// errDamaged is a file that did not arrive as it was sent.
var errDamaged = errors.New("nodeagent: the received file is not the one that was sent")

// fetch brings one file over, carrying on where a cut connection left off.
func (m *master) fetch(ctx context.Context, token, name, target string) error {
	fsys := m.agent.config.FS
	out, err := fsys.Create(target)
	if err != nil {
		return err
	}
	var written, size int64
	var hash string
	err = m.retry(ctx, func() error {
		incoming, err := m.calls.Fetch(ctx, token, name, written)
		if err != nil {
			return err
		}
		defer func() { _ = incoming.Body.Close() }()
		size, hash = incoming.Size, incoming.QuickHash
		n, err := io.Copy(out, incoming.Body)
		written += n
		if err == nil && written < size {
			err = io.ErrUnexpectedEOF
		}
		return err
	})
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return fmt.Errorf("nodeagent: receive %s: %w", name, err)
	}
	if written != size {
		return fmt.Errorf("%w: %d of %d bytes", errDamaged, written, size)
	}
	if hash != "" && m.agent.config.Hash != nil {
		got, err := m.agent.config.Hash(fsys, target, size)
		if err != nil {
			return err
		}
		if got != hash {
			return errDamaged
		}
	}
	return nil
}

// sendOutputs delivers the pictures of an answer, and the output of a conversion made from a sent file.
func (m *master) sendOutputs(ctx context.Context, token string, call runner.Call, mapping nodes.Mapping, sent map[int64]bool) error {
	if blobbing, ok := call.(runner.Blobbing); ok {
		for _, blob := range blobbing.Blobs() {
			if len(*blob.Data) == 0 {
				continue
			}
			err := m.retry(ctx, func() error {
				return m.calls.Send(ctx, token, blob.Name, nodes.Ref{}, bytes.NewReader(*blob.Data))
			})
			if err != nil {
				return err
			}
			// Sent beside the answer, so not in it.
			*blob.Data = nil
		}
	}
	producing, ok := call.(runner.Producing)
	if !ok {
		return nil
	}
	ref, wrote := producing.Produced()
	if !wrote || !sent[ref.Root] {
		return nil
	}
	name, err := mapping.Path(ref)
	if err != nil {
		return err
	}
	return m.retry(ctx, func() error {
		file, err := m.agent.config.FS.Open(name)
		if err != nil {
			return err
		}
		defer func() { _ = file.Close() }()
		return m.calls.Send(ctx, token, "output", ref, file)
	})
}

// reportProgress says every few seconds how far the errand is, until the returned stop is called.
func (m *master) reportProgress(ctx context.Context, token string, progress *jobs.Progress) (stop func()) {
	ctx, cancel := context.WithCancel(ctx)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		for m.agent.config.Clock.Sleep(ctx, progressEvery) == nil {
			var done, total int64
			if progress != nil {
				done, total = progress.Counts()
			}
			err := m.calls.Progress(ctx, token, done, total)
			if errors.Is(err, instancelink.ErrConflict) {
				m.mu.Lock()
				if one := m.runs[token]; one != nil {
					one.cancel()
				}
				m.mu.Unlock()
				return
			}
		}
	}()
	return func() { cancel(); <-finished }
}

// retry repeats a call until the instance takes or refuses it, or ctx ends.
func (m *master) retry(ctx context.Context, call func() error) error {
	backoff := firstBackoff
	for {
		err := call()
		if err == nil || errors.Is(err, instancelink.ErrConflict) || instancelink.Refused(err) {
			return err
		}
		if waitErr := m.agent.config.Clock.Sleep(ctx, backoff); waitErr != nil {
			return errors.Join(err, waitErr)
		}
		backoff = min(2*backoff, lastBackoff)
	}
}
