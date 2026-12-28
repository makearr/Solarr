# Transcoding library files

Solarr converts audio and video files already in a library to the library's target quality with the ffmpeg in the
image, as a background task at the lowest priority (`nice 19`, `ionice` idle). The master switch is off by default.

## Pipeline

1. **Analyse** (`transcode.analyze`, one job per enabled library): judges every measured file against the target and the
   target's setup from the facts the probe stored, reading no disk. A file is `needed`, `not_needed` (every skip rule
   passes) or `blocked` (for example a Dolby Vision profile 5 file). Reasons are structured data. A file the probe has
   not read yet waits for the next run. A new setup revision or target judges everything again and clears the
   attempts of files that failed.
2. **Dispatch** (`transcode.dispatch`, the registered task `transcode`, every five minutes and after each conversion):
   settles what a restart or a failed replace left (whether or not transcoding is switched on), queues the analyses and starts as many files as the lanes have room for.
   Libraries by priority, then least recently served; inside a library by its order; interrupted files first; never
   the file that ran last while another waits. Orders: found, alphabetical, largest, smallest, oldest, newest, and by
   distance to the target bitrate: `most_over_target` (largest bitrate share above it first) and `least_under_target`
   (files that need only a codec or container change and sit at or below it, the closest first); both sort on
   `size_ratio_pct` and `format_only`, which the analysis stores per file.
3. **Convert** (`transcode.file`, one job per file, never retried by the queue): for a music or spoken target decodes the original's sound in full first (`check.decode_source`; a damaged original ends as `failed`, `source_damaged`, and is left alone), probes the streams, analyses again with
   the real streams, checks free space against the root's reserve, picks the engine, then runs ffmpeg into
   `<root>/recycle-bin/.transcode/<id>.<pass>.<ext>`. A GPU step that fails in the first 5 % hands the file to the next
   step (CPU decode, then software when the setup allows the fallback); a later failure is an error.
4. **Check** (`Check`): streams, duration (within the setup's seconds or its share of the length, whichever is more; 1 s and 0.5 %), size against the original and against the target's range. A result that is
   too large goes down the setup's ladder (a higher CRF or a lower bitrate) for up to the configured extra passes, then
   fails with the code of the first failed check.
5. **Replace**: the original goes to the recycle bin (reason `transcoded`, own retention), the result takes its place,
   and one library transaction gives the media object its new size, hash and path. Each stage is journalled on the item.

## Samples

With "Encode short samples first" (`encode.sample_first`, on for a video target in quality mode) a video of at least
7.5 minutes is not encoded blindly: three clips of 15 s (as long as the keyframe distance when that is more, 60 s at
most) are encoded with the first engine. Their size plus the planned sound gives the size the result would have. More
than 10 percent over a size check, or less than 5 percent smaller than the original: the next pass of the ladder is
sampled. When the last pass is still more than 20 percent over, or would hardly get smaller (`hardly_smaller`), the file
ends as `failed` without a full encode and the original stays. "Transcode now" encodes in any case. Samples that cannot
be made change nothing.

## Fitting the picture

A target's resolution is a box (1080p: 1920 x 1080) the picture fits in with its shape kept, standing or lying: 2560x1440
becomes 1920x1080, 3440x1440 becomes 1920x804, a phone's 1440x2560 becomes 1080x1920. Up to 10 percent more passes as it
is (2048x1080, 1088 lines). `streams.crop_black_bars` (off) looks at eight places of the film and cuts off bars that are
there in all of them, when they are at least 3 percent of a side; like a filter it applies only to a picture that is encoded anyway.

`encode.ten_bit` (off) encodes 8-bit pictures in 10 bit; a GPU that cannot leaves the file to the CPU, when the setup
allows that. The target's encoder tune (animation, grain) reaches x265 and x264; GPU encoders have none.
`encode.keyframe_seconds` spaces the keyframes; a target capped at 15 frames a second or less ("Presentation") starts with 60.

## Languages and tracks

A library keeps the languages set in its row (Settings > Transcoding > Libraries), else the target's, else those of its
language profile (sound only). Changing them judges its files again. A track whose title or flag says commentary, audio
description, narration, isolated score or karaoke is never chosen while the film's own sound is there.

## Lanes and pausing

Four lanes (`cpu`, `gpu`, `audio`, `books`) are separate queues, each with a limit of its own in Settings; a second set applies while the web player converts,
and ffmpeg processes beyond it are paused (SIGSTOP). Pausing the `transcode` task in Status > Schedule stops running
conversions (they return as interrupted, no attempt spent) and holds the queue.

Until a person saves limits, each row follows the hardware (`settings.AutoLaneLimits`, resolved at read time from `transcode.CPUCores` and the best working encoder's engines). While nothing plays: CPU video one per 16 cores, GPU video as many as encode engines (none without a working encoder), Audio half the cores, Books a quarter, each but GPU at least 1. While the web player converts: CPU video 0, GPU video engines minus one, Audio a quarter of the cores, Books an eighth, at least 1. Nothing passes 16. A worker node follows the same rule with its own hardware until limits are typed for it. A file judged for the GPU while no encoder works here waits in the CPU lane instead. The cores are the container's CPU quota (cgroup v2 `cpu.max`, then v1 cfs), else the cores the process may be scheduled on, else every core. Saving a row stores its four numbers and stops it following; "Follow the hardware" returns it.

## Where a conversion shows

Status > Schedule lists a running conversion with the name of its file and the share of its duration done. A finished
one adds a `transcoded` row to the History page (file name, engine, bytes saved) and a `transcode:<id>` event on the
library topic that the interface may use to refresh.

## Transcode now

File details offer "Transcode now" (`POST /transcode/items/{id}/run`, administrators) for any file of a library with an
audio or video target. The item gets `force` in its override: the file runs ahead of the queue (interactive job priority)
with the library's target setup although the master switch or the library's row is off (safe mode and holds still stop
it), no stream is copied and no skip rule ends the plan, so a file that already matches is encoded again (reason
`forced_by_user`). A retry from the file list clears the flag.

## Originals and restore

The original of a converted file stays in the recycle bin for the setup's retention (Transcode > Settings > originals;
0 days follows the library's own bin retention). When the bin holds more converted originals than the size cap, the oldest
are purged after each conversion until it fits (0 = no cap). Restoring puts the converted file in the bin (reason
`transcode_reverted`, the library's retention), brings the original out, gives the library the original's size, hash and
path, and rests the file as `not_needed` (reason `restored_by_user`) until a person retries it; the savings statistics
subtract the conversion. A restore is refused when the original was purged or something else sits at its path, and a restart
in the middle of one finishes it, or forgets it when nothing had moved yet.

## API

All administrator only: `GET /transcode/summary` (counts per library, savings, health, originals kept, setup warnings),
`GET /transcode/items` (state, library, kind and path filters, cursor by id), `GET /transcode/items/{id}` (with the stored plan),
`POST /transcode/items/retry` (ids or a filter minus `excluded_ids`, optional `override`, `preview` only counts),
`POST /transcode/items/{id}/restore` (409 when the original is gone or its path is taken) and `POST /transcode/health/{kind}/resume`.

## Failures

Three errors on one file end it as `failed` until retried. Three consecutive failures of different files put that kind
into probing (one file far away at a time) and then backoff (5 minutes doubling to 6 hours), so a broken system does
not burn files into `failed`. A refused result is not an error for this purpose.

## After a crash

At the first dispatch after a start: a half-done replace is finished (the result is placed and recorded) or undone
(the original is restored from the bin), a running item with no job returns as interrupted, and work files no journal
names are deleted. The library ends with the original or the result known and present, never neither or both. A run a
person started is queued again instead.

What cannot be settled yet (its root is offline, a disk answers with an error, something else sits at the result's path)
keeps its journal and its work file, and every later dispatch tries again. The same holds for a replace or restore that
fails half way without a restart: the file stays `running` until it is finished.

## Containers

A stream the output container cannot hold is converted even when the target names no codec for it: `containerHolds` in
`planstreams.go` lists what MP4, M4A, WebM, Matroska, MP3, FLAC and Opus take, the first of each list being the one
converted to (lossless sound for M4A becomes ALAC). A target without a video codec keeps the source's when it can be encoded.

## Comics

A library whose media type is comics converts as kind `comic` through the same items, dispatcher, lanes (the `books` lane, as the
work is light), replace, recycle bin and restore. There is no ffmpeg run: `internal/platform/comicrepack` unpacks the
archive (cbz, cbr, cb7, cbt) into the work folder and writes a store-only cbz with the pages in natural order and
`ComicInfo.xml` kept; macOS and desktop litter is left out. What changes follows the target alone: a non-cbz container
becomes cbz; pages are re-encoded to `image_format` (webp or jpg) at `image_quality` when the file's commonest page
format differs; pages are downscaled to `page_long` x `page_short`, never upscaled, when the median page is more than
10 percent above. A page the encoder cannot make smaller keeps its bytes. A repack that changes only pages and saves
under 10 percent leaves the file alone (`saves_too_little`, not needed). The setup editor's video and audio switches
do not apply. A file that is not a comic archive (a PDF) is not needed; one with no pages or an unreadable archive is
blocked.

## Ebook conversion

`internal/platform/ebookconv` converts ebooks without a heavy tool: plain text and html are written as epub and an epub
is repacked (mimetype first and stored, desktop litter dropped) in pure Go. Every other format goes through pandoc when
`pandoc` is on PATH, which only the `-full` image variant carries (`docker build --build-arg WITH_PANDOC=1`); without it
those conversions are not offered and `ebookconv.ErrNeedsPandoc` says why. Calibre is not used. A book library whose quality target names a container (epub) converts as kind `ebook` in the `ebook` lane:
the file name is judged against the container, a txt or html file is written as epub in Go, any other format goes to
pandoc, and a file nothing here reads is refused as an unsupported container. The result replaces the original through the bin.
