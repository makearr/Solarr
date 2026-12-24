# Library findings

A finding is one problem one check sees with one subject: a file, a work or a root folder. Manage > Files > Findings,
the badges on file rows and the Health count all read the same rows.

## The pieces

| Where | What |
|---|---|
| `internal/identify/findings` | The table of checks (key, category, nature, action), one pure evaluator per group, the lifecycle rules |
| `internal/identify/audiotruth` | What measured audio facts mean; pure |
| `internal/scanning/audiofacts` | Takes the measurements with ffmpeg; every failure leaves a fact unknown |
| `internal/db/library` (`Findings`, `AudioFacts`) | The `finding` and `audio_facts` tables; open counts are kept in `counter` by triggers |
| `internal/service/librarycheck` | The daily task, the fix and undo runs |

## Raising findings from elsewhere

Add a row to the table in `findings/check.go` (a `Key`, its `Category`, `Nature` and `Action`) and the web words
`finding.<key>.label` and `finding.fact.<fact>`. Then hand observations to a `findings.Recorder`:

```go
type Recorder interface {
	Record(ctx context.Context, observations []Observation) error
}
```

`library.NewFindings(store, clock)` is one. An observation names the check, the subject (`Kind`, `SubjectID`), the root
folder it is on (the page filters and authorises by it), a label for a person, whether it is failing and the measured
evidence. Rules:

- **Unknown is silence.** A check that cannot tell reports nothing for that subject; it neither raises nor closes.
- A subject observed as passing closes its open finding.
- A fixed finding is not raised again for 7 days. A dismissed one stays dismissed until its evidence changes, also when
  the same path comes back under a new file id.
- A removed file takes its findings with it, except the fixed ones, which undo reads.

A check with `Action` `NoAction` needs nothing more. A new action is implemented in `librarycheck`.

## Fixing

Nature `safe` is part of "Fix all safe"; `destructive` is fixed only when chosen by id; `review` is never fixed. Before a
file is removed it is probed and measured again and must fail the same check again; offline, read-only and unwritable
roots are left alone. The file goes to the recycle bin (7 days), its hashes and its release are blocked, and what it held
is wanted again. Undo restores the files, lifts those two blocks and dismisses the finding. Tag values are not undone:
there is no log of them yet.

## Import gates

Music's automatic import measures arriving files before placing them. Cut short, mostly silent and damaged lossless files
(each switchable per library) queue the unit for review; a download that brought nothing else is failed, its release
blocklisted and searched again, and the client is not told to remove it. A person committing the held unit is not gated.
