package iogate

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/platform/clock"
)

func newGate(fake clock.Clock, capacity int, onWait func(string)) *Gate {
	return New(fake, Options{Capacity: func(string) int { return capacity }, AgeStep: 10 * time.Second, OnWait: onWait})
}

// waitFor starts Acquire in the background and returns the channel its release arrives on.
func waitFor(g *Gate, group string, class Class) <-chan func() {
	out := make(chan func(), 1)
	go func() {
		release, err := g.Acquire(context.Background(), group, class)
		if err == nil {
			out <- release
		}
	}()
	return out
}

func waitingOn(t *testing.T, g *Gate, group string, want int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for g.Waiting(group) != want {
		if time.Now().After(deadline) {
			t.Fatalf("waiting = %d, want %d", g.Waiting(group), want)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestAcquire_TheMostUrgentWaiterGetsTheNextSlot(t *testing.T) {
	g := newGate(clock.NewFakeAtEpoch(), 1, nil)
	first, _ := g.Acquire(context.Background(), "d", ClassImport)
	scan := waitFor(g, "d", ClassScan)
	waitingOn(t, g, "d", 1)
	imp := waitFor(g, "d", ClassImport)
	waitingOn(t, g, "d", 2)

	first()
	select {
	case release := <-imp:
		release()
	case <-time.After(2 * time.Second):
		t.Fatal("the import must go before the earlier-waiting scan")
	}
	select {
	case release := <-scan:
		release()
	case <-time.After(2 * time.Second):
		t.Fatal("the scan must follow once the import is done")
	}
}

func TestAcquire_BulkWorkThatWaitedLongNeverOvertakesUrgentWork(t *testing.T) {
	fake := clock.NewFakeAtEpoch()
	g := newGate(fake, 2, nil)
	first, _ := g.Acquire(context.Background(), "d", ClassImport)
	second, _ := g.Acquire(context.Background(), "d", ClassImport)
	previews := waitFor(g, "d", ClassPreviews)
	waitingOn(t, g, "d", 1)
	fake.Advance(95 * time.Second) // nine steps: previews would count as playback without the floor
	rename := waitFor(g, "d", ClassRename)
	waitingOn(t, g, "d", 2)

	first()
	select {
	case release := <-rename:
		release()
	case <-time.After(2 * time.Second):
		t.Fatal("a rename must go before bulk work however long that waited")
	}
	second()
	release := <-previews
	release()
}

func TestAcquire_PlaybackNeverWaitsForTheSlotsOfOtherWork(t *testing.T) {
	g := newGate(clock.NewFakeAtEpoch(), 2, nil)
	first, _ := g.Acquire(context.Background(), "d", ClassImport)
	second, _ := g.Acquire(context.Background(), "d", ClassDrain)
	defer first()
	defer second()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	release, err := g.Acquire(ctx, "d", ClassPlayback)
	if err != nil {
		t.Fatal(err)
	}
	release()
	if g.Waiting("d") != 0 {
		t.Fatal("playback waited behind two copies")
	}
}

func TestAcquire_PlaybackHoldersAreCapped(t *testing.T) {
	g := newGate(clock.NewFakeAtEpoch(), 1, nil)
	var releases []func()
	for range maxPlaybackHolders {
		release, err := g.Acquire(context.Background(), "d", ClassPlayback)
		if err != nil {
			t.Fatal(err)
		}
		releases = append(releases, release)
	}
	extra := waitFor(g, "d", ClassPlayback)
	waitingOn(t, g, "d", 1)
	releases[0]()
	release := <-extra
	release()
	for _, release := range releases[1:] {
		release()
	}
}

func TestAcquire_AShrunkDiskStillAdmitsOneUrgentTaskBesideBulkWork(t *testing.T) {
	g := newGate(clock.NewFakeAtEpoch(), 1, nil)
	scan, _ := g.Acquire(context.Background(), "d", ClassScan)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	imp, err := g.Acquire(ctx, "d", ClassImport)
	if err != nil {
		t.Fatal(err)
	}
	second := waitFor(g, "d", ClassRename)
	waitingOn(t, g, "d", 1)
	imp()
	release := <-second
	release()
	scan()
}

func TestAcquire_BulkWorkLeavesOneSlotForUrgentWork(t *testing.T) {
	g := newGate(clock.NewFakeAtEpoch(), 2, nil)
	scan, _ := g.Acquire(context.Background(), "d", ClassScan)
	second := waitFor(g, "d", ClassProbe)
	waitingOn(t, g, "d", 1)
	imp, err := g.Acquire(context.Background(), "d", ClassImport)
	if err != nil {
		t.Fatal(err)
	}
	if g.Waiting("d") != 1 {
		t.Fatal("the second bulk task must keep waiting while the last slot is for urgent work")
	}
	imp()
	scan()
	release := <-second
	release()
}

func TestAcquire_GroupsDoNotShareSlotsAndWaitingIsAnnounced(t *testing.T) {
	var announced []string
	g := newGate(clock.NewFakeAtEpoch(), 1, func(group string) { announced = append(announced, group) })
	a, _ := g.Acquire(context.Background(), "a", ClassScan)
	b, _ := g.Acquire(context.Background(), "b", ClassScan)
	if len(announced) != 0 {
		t.Fatalf("announced %v, want nothing: nobody waited", announced)
	}
	blocked := waitFor(g, "a", ClassProbe)
	waitingOn(t, g, "a", 1)
	a()
	release := <-blocked
	release()
	b()
	if len(announced) != 1 || announced[0] != "a" {
		t.Fatalf("announced %v, want [a]", announced)
	}
}

func TestAcquire_ACancelledWaiterLeavesTheQueueAndIdleFollows(t *testing.T) {
	fake := clock.NewFakeAtEpoch()
	g := newGate(fake, 1, nil)
	held, _ := g.Acquire(context.Background(), "d", ClassScan)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { _, err := g.Acquire(ctx, "d", ClassProbe); done <- err }()
	waitingOn(t, g, "d", 1)
	cancel()
	if err := <-done; err == nil {
		t.Fatal("a cancelled wait must fail")
	}
	if g.Waiting("d") != 0 {
		t.Fatal("the cancelled waiter must leave the queue")
	}
	held()
	if g.Idle("d", time.Minute) {
		t.Fatal("a group used a moment ago is not idle")
	}
	fake.Advance(2 * time.Minute)
	if !g.Idle("d", time.Minute) {
		t.Fatal("a group untouched for the window is idle")
	}
}

type countingTurns struct{ taken, given int }

func (c *countingTurns) AcquirePaths(context.Context, string, []string) (func(), error) {
	c.taken++
	return func() { c.given++ }, nil
}

func TestReader_EveryReadIsATurnAndNothingIsHeldBetweenReads(t *testing.T) {
	turns := &countingTurns{}
	ctx := WithTurns(context.Background(), turns)
	reader := Reader(ctx, "playback", "/lib/a.mkv", strings.NewReader("abcdef"))
	buffer := make([]byte, 4)
	n, err := reader.Read(buffer)
	if err != nil || n != 4 || string(buffer[:n]) != "abcd" {
		t.Fatalf("read %q err %v", buffer[:n], err)
	}
	if turns.taken != 1 || turns.given != 1 {
		t.Fatalf("turns taken %d given %d, want 1 and 1: the turn ends with the read", turns.taken, turns.given)
	}
	if _, err := reader.Seek(0, io.SeekStart); err != nil || turns.taken != 1 {
		t.Fatalf("a seek reads nothing and takes no turn: err %v taken %d", err, turns.taken)
	}
}

func TestAcquire_ConversionsGoLastEvenWhenTheyWaitedFirst(t *testing.T) {
	fake := clock.NewFakeAtEpoch()
	g := newGate(fake, 1, nil)
	held, _ := g.Acquire(context.Background(), "d", ClassImport)
	conversion := waitFor(g, "d", ClassTranscode)
	waitingOn(t, g, "d", 1)
	previews := waitFor(g, "d", ClassPreviews)
	waitingOn(t, g, "d", 2)

	held()
	select {
	case release := <-previews:
		release()
	case <-conversion:
		t.Fatal("a conversion must not overtake the previews that waited behind it")
	case <-time.After(2 * time.Second):
		t.Fatal("nobody got the slot")
	}
	select {
	case release := <-conversion:
		release()
	case <-time.After(2 * time.Second):
		t.Fatal("the conversion never got the slot")
	}
}

func TestAcquireShared_ScanBatchesHoldOneSlotTogetherAndDrainForAWaiter(t *testing.T) {
	fake := clock.NewFakeAtEpoch()
	g := newGate(fake, 2, nil)
	first, _ := g.AcquireShared(context.Background(), "d", ClassScan)
	joined := make(chan func(), 1)
	go func() {
		release, err := g.AcquireShared(context.Background(), "d", ClassScan)
		if err == nil {
			joined <- release
		}
	}()
	var second func()
	select {
	case second = <-joined:
	case <-time.After(2 * time.Second):
		t.Fatal("a second scan batch must join the first one's turn")
	}

	probe := waitFor(g, "d", ClassProbe)
	waitingOn(t, g, "d", 1)
	// A less urgent waiter that has only just arrived does not stop a batch joining.
	joins := func(why string) func() {
		t.Helper()
		got := make(chan func(), 1)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		release, err := g.AcquireShared(ctx, "d", ClassScan)
		if err != nil {
			t.Fatalf("%s: %v", why, err)
		}
		got <- release
		return <-got
	}
	joins("a batch beside a fresh probe waiter")()
	fake.Advance(10 * time.Second)
	late := make(chan func(), 1)
	go func() {
		release, err := g.AcquireShared(context.Background(), "d", ClassScan)
		if err == nil {
			late <- release
		}
	}()
	waitingOn(t, g, "d", 2)

	first()
	waitingOn(t, g, "d", 2)
	second()
	select {
	case release := <-probe:
		release()
	case <-time.After(2 * time.Second):
		t.Fatal("the probe that waited an age step gets the drained turn")
	}
	select {
	case release := <-late:
		release()
	case <-time.After(2 * time.Second):
		t.Fatal("the scan batch held back must run after the probe")
	}
}

// More urgent work drains the shared turn at once, however briefly it has waited.
func TestAcquireShared_UrgentWorkStopsBatchesJoiningAtOnce(t *testing.T) {
	g := newGate(clock.NewFakeAtEpoch(), 1, nil)
	first, _ := g.AcquireShared(context.Background(), "d", ClassScan)
	second, _ := g.AcquireShared(context.Background(), "d", ClassScan)
	imported := waitFor(g, "d", ClassImport)
	var release func()
	select {
	case release = <-imported:
		// A disk shrunk to one slot lets a single urgent task share it with the bulk work.
	case <-time.After(2 * time.Second):
		t.Fatal("the import must be admitted beside the scan")
	}
	waiting := waitFor(g, "d", ClassImport)
	waitingOn(t, g, "d", 1)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if joined, err := g.AcquireShared(ctx, "d", ClassScan); err == nil {
		joined()
		t.Fatal("a batch joined while more urgent work waited")
	}
	release()
	select {
	case next := <-waiting:
		next()
	case <-time.After(2 * time.Second):
		t.Fatal("the second import never ran")
	}
	first()
	second()
}

func TestQuietFor_OnlyOwnClassHoldingAndNobodyWaiting(t *testing.T) {
	g := New(clock.NewFakeAtEpoch(), Options{Capacity: func(string) int { return 3 }})
	if !g.QuietFor("d", ClassProbe) {
		t.Fatal("a group nobody used is quiet")
	}
	own, err := g.Acquire(t.Context(), "d", ClassProbe)
	if err != nil {
		t.Fatal(err)
	}
	if !g.QuietFor("d", ClassProbe) {
		t.Error("a group held only by the asker's own class is quiet")
	}
	stream, err := g.Acquire(t.Context(), "d", ClassPlayback)
	if err != nil {
		t.Fatal(err)
	}
	if g.QuietFor("d", ClassProbe) {
		t.Error("a group a stream reads is not quiet")
	}
	stream()
	own()
	if !g.QuietFor("d", ClassProbe) {
		t.Error("a group everything released is quiet again")
	}
}
