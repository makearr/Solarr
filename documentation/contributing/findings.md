# Library findings

A finding is one problem one check sees with one subject: a file, a work or a root folder. Review > Problems,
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
- A fix that was cut off (the process died before it reported) is opened again after an hour.
- A fixed finding is not raised again for 7 days. A dismissed one stays dismissed until its evidence changes, also when
  the same path comes back under a new file id.
- A removed file takes its findings with it, except the fixed ones, which undo reads.

A check with `Action` `NoAction` needs nothing more. A new action is implemented in `librarycheck`.

## Fixing

Nature `safe` is part of "Fix all safe"; `destructive` is fixed only when chosen by id; `review` is never fixed. A file
much shorter than listed is `destructive`: it can be a genuine short edit or a wrong match, and measuring again gives the
same answer. Before anything is removed every copy of the file is probed and measured again and each must fail the same
check; if one passes or cannot be measured, all are kept. Offline, read-only and unwritable roots are left alone. The
files go to the recycle bin for as long as its own setting keeps files, their hashes and release are blocked, and what
they held is wanted again. Undo restores the files, lifts those two blocks and dismisses the finding. Tag values are not
undone: there is no log of them yet. A run's report is held in memory; after a restart the run answers as finished and
lost, with the count that can still be undone.

## Held changes and anomalies

A refresh that reads like another work under the same id (the new title shares no word with the old, no other name
keeps the old one and the year moved by more than one) writes nothing of the work, and one that would remove more than a
quarter of a series' episodes removes none. Both raise a finding with old and new values (`title_changed`,
`parts_lost`; action `accept`): **Accept** reads the work again and applies exactly that change, **Keep old** (dismiss)
leaves it held. Only works with files are held. A held change always has an open finding with what is held now: the
7 days of quiet after a fix do not apply, and only **Keep old** for that very change stays closed. The daily task also flags, without acting, an impossible year and a
file under half or over twice the listed length of its work (works made of parts are not judged).

## What counts as damaged

Only the decoder's complaints during decoding count; what ffmpeg prints while opening a file is about headers, tags and
cover pictures. A lossless file is damaged when it has such complaints and either its own checksum disagrees or samples
are missing. A matching checksum overrules them, and junk after the last frame (an ID3v1 tag) loses no sample.

## Import gates

Music's automatic import measures arriving files before placing them. Cut short, mostly silent and damaged lossless files
(each switchable per library) queue the unit for review; a download that brought nothing else is failed, its release
blocklisted and the client is not told to remove it. The first such release of an item is searched again at once; from
the second the item waits, longer each time, as for a download that turned out to be something else. A person committing the held unit is not gated.

## Tag and album checks

`tags_empty` (safe; only where the tag writer does not fill the fields itself), `tags_disagree` and
`tags_other_album` (review), `cover_missing` and `metadata_gaps` (safe; the album is refreshed). They run on the roots
the audio checks run on, for music; the tags are read into `tag_facts`, dropped again by any tag write and by a scan that sees the file changed (size, content or modification time). `tags_empty`
is fixed by filling, logged under the finding's batch, and its undo puts exactly those fields back.

A refresh fix only asks: the finding stays open, shows when it was asked (`finding.asked_at`) and closes when a check
passes. A run over a filter ("Fix all safe") leaves an album asked about in the last 30 days alone; findings chosen by
hand are always asked. The run report counts these as "asked again", never as fixed.

`work_switched`: a scan reads a file again when it changed, moved or came back. Where that reading names another title
than the one the file is on (not by id, not by folded title; an unverified placeholder counts as none), the file is not
attached to it and the finding names both (`Physical.HoldSwitched`, asked by the shared scan consumer and comic's).
Dismiss keeps it. Accept moves only that file, the way placing it in Review does (`PlaceElsewhere`: taken off its work,
queued, placed by the new reading's source id, and learned as a correction); Undo moves it back by the old ids, which
the evidence keeps (`id_new`, `id_old`, never shown). A file no library places stays in Review. An album whose files name several albums or album
artists is `tags_disagree`, and a file carrying another release group's id `tags_other_album`.

