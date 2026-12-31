# Media tools in the image

> **Level: 🔴 Expert.** ffprobe, fpcalc and the tagging helper inside the image.

ADR-30 keeps the Go binary pure and static and puts the two things with no good pure-Go
implementation into the **image** instead: acoustic fingerprinting and tag writing. They
are invoked as batched subprocesses through one `MediaTool` interface
(`internal/platform/mediatool`).

Every ffmpeg and ffprobe call (probing, hashing, previews, playback conversion, subtitles) runs with `-protocol_whitelist file`, so a playlist disguised as a video cannot read other files or reach internal hosts. Hash and fingerprint frame reads decode on the GPU when one is passed in, with CPU fallback.

`ffmpeg`, `chromaprint` and `py3-mutagen` are in the Dockerfile's runtime stage, with the tag writer `solarr-tag` beside
them. The image builds on `alpine:3`, which carries all three for both released architectures.

## Why these tools

`ffprobe` is needed regardless (ADR-39: a release name states claims, a probe states facts), and `fpcalc` on top of it costs
about 2 MB. Reading tags needs no tagger: `ffprobe -show_format` reads `MUSICBRAINZ_TRACKID` on FLAC, MP3 and M4A, so the
read path is ffprobe alone.

Writing needs a helper. ffmpeg silently drops a custom tag on M4A (MP4 keeps it in a freeform atom), and it rewrites the
container instead of editing tags in place, which "fill gaps only, never overwrite" (section 19.5) rules out. `py3-mutagen`
does both correctly for about 57 MB of image; `kid3-cli` would have cost 542 MB.

## The tag writer

`solarr-tag`
(`internal/platform/mediatool/solarr-tag`, ~110 lines of Python) takes a JSON list of
`{path, fill, set, cover, wrote, change, uncover}` as its one argument: `fill` keys are written only where the file has
no value, `set` keys wherever the value differs -- a track or disc number is compared without its total,
a date by the year asked for, a genre ignoring case, so a file never loses detail it has -- and `cover` (a JPEG path) is embedded only when
the file carries no picture (FLAC picture block, ID3 `APIC`, MP4 `covr`, Ogg
`METADATA_BLOCK_PICTURE`). A file with nothing to change is not saved. It answers per file with
the keys it changed; `WriteTags` batches 200 files a run. Keys are Picard's; MP4's easy interface
lacks the release group and release track ids, which the helper registers under Picard's
freeform names. Because the helper reads through mutagen, it sees an MP3's recording id (a UFID
frame ffprobe does not show). Verified 2026-09-29 on FLAC, MP3, M4A and Opus: a second run
changes nothing. A pure-Go writer per format can replace the helper later behind the same
interface. It answers each changed field's value before and after, read back from the file.

## Empty tags, the log and undo

"Fill empty tags" (on by default) writes album, album artist, title, numbering, date and genre only where a file has
none; "Write metadata to tags" also replaces what differs. A file changed in the last 10 minutes is left for a later run.
Every changed value is logged (`tag_write_log`, one row per field) before the tagged copy replaces the file, and shown
under Files > Tag changes. The log is what keeps a person's edit: a field Solarr wrote and somebody changed or removed
since is not written again, and nor is one that was undone, and a picture is embedded once only. Undo and "write again"
send `change` pairs: a value is written only while the file still says what is expected. A removed picture cannot be
written again, the log holding only its checksum. With the audio check off and no copy needed, a file is saved in place
and logged right after.

The history belongs to a file, not to a path. Each row keeps the written file's audio MD5 (one more read of a written
file when the audio check is off), so a renamed file and a tagged copy split off a download keep their history (the scan
moves the rows to the new object), an outside tag edit keeps it too, and another file at the same place starts without
one: it gets its cover and its empty fields, and an undo of an old run leaves it alone and marks the change "the file was
replaced". Where either hash is unknown, only the same object counts.

## The audio is left alone

With "Check the audio after writing tags" on (the default), the writer never saves a library file in place. It tags
`<name>.solarr-tag` (a block clone where the filesystem has one, else a copy), hashes the audio packets of both
(`ffmpeg -map 0:a -c copy -f md5`, no decode) and renames the copy over the file only when they are equal; the file keeps
its mode and owner. A difference keeps the original, records `tag_write_audio_changed` and fails the job, and the same write
is not tried again until the wanted tags change. It fails open: with no ffmpeg, or an original that cannot be hashed, the
write goes through and is logged as unverified. A copy that cannot be hashed next to an original that can is not taken and
is tried on the next run. Without block cloning, every written file costs one more copy of itself.

## The golden tag corpus

`internal/platform/mediatool/testdata/tagging` holds, per scenario and container (AIFF, FLAC, M4A, MP3, Ogg Vorbis, Opus),
the exact frames a write leaves, read back with `solarr-tag --read`. The files are generated by ffmpeg. These tests need
ffmpeg and mutagen: `make test-media` (part of `make verify`) runs them, `make tag-golden` rewrites the goldens after a
deliberate change.

## Files a download still links to

Import places by reflink, hardlink or copy, so a hardlinked library file is the download's file. The tag writer
never saves such a file in place (a torrent client would see its payload change and re-download it). By default the
file waits until the link is gone; with "Tag files a download still links to, on a separate copy" on, the writer tags a
copy next to it (`<name>.solarr-tag`) and renames it over the library name, so the download keeps the original bytes.
That costs the file's size twice while the download exists. An edit that embeds a cover goes through the same copy
even for an unlinked file, because the larger tag block can shift the audio and a kill mid-write would leave it broken.
Text-only edits on an unlinked file are saved in place.

## How the tools are called

`internal/platform/mediatool` is ADR-30's interface. `mediatool.Tool` rather than
`MediaTool`, because `mediatool.MediaTool` stutters.

**ffprobe takes one file per invocation**, so ADR-30's "one invocation per import
batch" cannot be met literally. What ADR-28 actually rules out — a synchronous
subprocess round trip on the caller's hot path — is met instead: the batch is one
call, and inside it invocations run with bounded concurrency, **sixteen per tool across
every concurrent call**. The scan identifies several directories at once; a per-call
limit multiplied with them and thrashed the storage.

| | 200 files, local disk | cold files, NAS over NFS (2026-09-27) |
|---|---|---|
| Sequential | 8 s (40 ms each) | 2 files/s |
| 8-way | 1 s (5 ms each) | 7 files/s |
| 16-32-way | | 7-12 files/s; beyond that READs took 1.2 s each |

On a NAS the probe, not identification, is what bounds a first scan: plan on hours for a
six-figure library. A pure-Go tag reader would avoid the process spawns, but **ADR-39 needs
ffprobe on every file regardless** — a release name states claims, a probe states
facts — so reading tags from the same invocation is free and a second pass would
not be.

**One unreadable file does not fail a batch.** At 500k files there is always one, so
each result carries its own error and the batch returns. Results are matched to
requests **positionally**, never by the filename a tool echoes back.

## Running outside Docker

`ffprobe`, `fpcalc`, `ffmpeg` and `solarr-tag` (with Python 3 and mutagen) must be on `PATH`.
`ffmpeg` copies a file's embedded cover art out unchanged (`EmbeddedPicture`). Album covers come
from the sources `metadata.cover_sources` orders: the cover file in the album folder (`folder`: `cover`,
`folder` or `front`, jpg or png, at least 300 px on the short edge, not in a folder shared with another
album), the Cover Art Archive, the first audio file of the album that carries a picture, TheAudioDB.
Startup logs
one warning naming every missing tool rather than each file failing obscurely at scan time,
and a missing tool degrades: the import proceeds, and tag write-back is recorded as deferred
rather than dropped.

## Conversion (transcoding)

Library conversion runs `ffmpeg` under `nice -n 19` and `ionice -c 3` in its own process group, with `-protocol_whitelist file`. The image's ffmpeg has no `libfdk_aac` and no NVENC; AAC is the native encoder and Opus, FLAC, x264, x265, SVT-AV1 and libvpx-vp9 are software engines. See `transcoding.md`.

## Defective files

The probe marks a file defective when it is empty, when ffprobe cannot read it on two attempts, or when the last eight seconds of a video or audio file do not decode (a download cut short; `ffmpeg -xerror`, skipped under 30 seconds and when Settings, General, "Check the end of each file" is off). A later good probe clears the mark. `file_defect` holds the reason and the tool's message; a library's Files, Defective page lists them and offers Re-request (recycle bin, the items they satisfied are wanted again, the works are searched where searching is allowed) and Delete (recycle bin). Both use the one recycle engine, so nothing is lost. Comic archives (cbz, cbr, cb7, cbt) are checked by the comic module's own probe at scan time: an unreadable archive is "unreadable", one with no page image "empty".

### Retag to a release

An album's page offers its releases; the preview asks the helper for a dry run (`replace` with `dry`) over every
file and lists the changes to disc and track numbers, totals, date, release id, label, barcode and catalogue number.

- A file is placed by its recording id, else by disc, number and title together, never by the number alone; two
  files on one track place neither. Unplaced, read-only, unreadable and download-linked files are listed and left.
- What the release does not say stays in the file.
- Applying previews again and writes only files whose token (path, size, mtime, changes) is unchanged, guarded by
  the value each field held. The writes are in the tag log as a retag, so each can be undone, and the automatic
  writer no longer overwrites those fields.
- The album in Solarr stays matched as before: tracklist and wanted state do not move to the chosen release.

Pictures are made a few at a time (half the cores, at least two), and together hold at most 100 million decoded source
pixels, about 400 MB: a large scan waits for the others instead of adding to them.
