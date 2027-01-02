# Naming

> **Level: 🟡 Advanced.** How files and folders are named.

How a library names its files: Lidarr's model, per library (the 2026-09-19 review).

## Shape

A media type declares its naming as data (`naming.Scheme`, ADR-23): **slots** (music: Artist
Folder Format, Standard Track Format, Multi Disc Track Format), the **tokens** they may use with
the help text the token builder shows, and named **presets**, the first being the default.
A library owns one `naming_profile` (settings.db, created on first save) with a template per slot
in `naming_format`; a library never saved uses the default. Validation happens on write, through
the media type's scheme, for the interface and for a YAML restore alike.

Music renders `artist_folder + "/" + track format`, the multi-disc format when a release has
more than one disc. A `/` in a template starts a folder; a `/` inside a value never does.

## Characters

Applied to every path component after rendering, **template literals included** (the user's
answer, 2026-09-24):

| Replace Illegal Characters on | off |
|---|---|
| `\` `/` → `+`, `?` → `!`, `*` → `-`, `< > \| "` removed | all of those removed |
| `:` per Colon Replacement: delete, `-`, ` -`, ` - `, or smart (`": "` → `" - "`, `":"` → `"-"`) | `:` removed |

Then a doubled separator (`  `, `--`, `..`, `__`) becomes one and trailing separators go —
what an empty token leaves behind. The default multi-disc template writes `{medium:0}-{track:00}`
(`2-05`) itself since 2026-09-25, so no colon reaches the replacement.

These are exactly the characters an SMB share turns into 8.3 names (`C*Bomlbor`, a trailing dot
as in `Cibiz M.`); symbols such as `★` are valid there and kept.

## Token spellings

As Lidarr: `{Artist.Name}` / `{Artist_Name}` / `{Artist-Name}` put that separator between the
value's words; `{ARTIST NAME}` and `{artist name}` change its case. One-word tokens (`{track}`,
`{medium}`) are never re-cased. `{track:00}` pads; `{Track Title:.30}` truncates.

## Telling editions and artists apart (music)

`{Explicit}` is `[E]` for an explicit edition, `[C]` for a clean one and empty when no provider says: the MusicBrainz
release comment first, else Deezer's explicit mark by barcode (which never says clean). `{Artist Disambiguation}` is
the MusicBrainz comment on the artist, else their country; put it in `[ ({Artist Disambiguation})]` so an empty one
leaves no brackets. A first import of an artist the library does not know yet leaves it empty; Rename offers the change.

A library under **Explicit or clean** (its metadata page) ranks releases marked that way higher, and takes that edition
when the files fit both equally. It rejects nothing.

## What a file is (music)

`{Quality Title}`, `{MediaInfo ...}`, `{Artist MbId}` and `{Album Disambiguation}` take what is stored of the file, artist
and album. At import a file is probed before it is named only when a format holds a `MediaInfo` or `Quality` token. The
quality is named from the measurement (`FLAC`, `FLAC 24bit`, `MP3-320`), not from the release name. The album comment is
MusicBrainz's and is stored when the album is next enriched.

## Rename Tracks

Off, a file keeps the name it arrived with and still goes into the rendered folders. The Import
screen's rename checkbox can only turn renaming off for one import, never override a library.

## Extra files

Lidarr's and Sonarr's "Import Extra Files", per library under File management -> Importing: each media type
declares its own default (`media.Descriptor.ExtraFiles`): music off with `lrc,cue,log,nfo`, TV on with `srt`.
Only files inspect did not class as media are considered. A file whose name matches a track's
(case-insensitive, without extension) takes that track's new name with its own extension; any
other goes to the folder the tracks beside it went to, under its own name. An existing file is
never overwritten; a skipped extra is logged and never fails the album. Extras are recorded in
`import_unit_extra`, so reverting the session recycles them with the tracks.

## Apply to library

`POST /categories/{id}/rename` runs one rename per root the library uses, through the move
engine (ADR-51), touching only that library's works. Preview first; read-only roots refuse unless
they allow renaming. Music, TV and movies share one engine (`renamejob.Engine`); the media type only names a
work's files. A file two works hold (a crossover episode) stays where it is.

A file whose new name another file of the job still holds moves after it, so a chain runs from its free end. Files
that hold each other's names (renumbered episodes swapping) are opened by setting one aside as
`<name>.solarr-swap-<job>.<ext>` in its own folder, companions too, recorded in the library; the others move and it
follows. A pause waits for the round to finish, a stopped run is completed by the next one, and a file that cannot
move gets its own name back, or stays under the waiting name, which its error then states. This is the move job's,
so every kind of move has it.

Files that are no media move with their file in the same item (`move_item_companion`): one named like it plus an
ending (`.en.srt`, `.nfo`, `-thumb.jpg`, `.lrc`) takes the new name with that ending; when every media file of a
folder moves to one new folder (an album, a season, a movie, and the artist or series folder above), the folder's
other files (`cover.jpg`, `tvshow.nfo`) go with it. An audio or video file is never a companion, and a companion
whose new name is taken stays where it is.

### Rename Existing Files

The naming's `rename_existing` is per library. `never` hides Apply to library and refuses the rename (409) on the
library, the root and a work's page; `on_request` (the default) previews, then renames on accept; `automatic` also
lets the nightly task "Rename libraries set to rename automatically" plan the rename as a manual one is and start it.
A library whose last rename job is still planned, running or paused is skipped for that run.

## Episodes named before their title was known

An episode still titled TBA is held from import for up to 48 hours after it aired, as the library's **Episode Title
Required** asks (File management, Importing: always, the default; only for whole-season releases; never); see
[downloads](downloads.md). One imported anyway is named "TBA". The registered task **Rename episodes whose title
arrived** (every 6 hours, `tv.TitleRenameJob`) renames such files once a refresh has brought the title, in libraries
that rename their files. Only the file's name changes, with its companions: it stays in its folder, so a series is
never split between an old folder and a new one, and no other file of the series is touched.

## Moving a work to another library

Work page or a selection -> **Move to library** (administrator): a work goes to another library of its media type,
its files from the source library's roots to one root of the target (on the same filesystem when one is, else the
one with the most room), named by the **target's** naming, companions along, through the one move engine (reason
`CATEGORY`, `renamejob.Engine.StartLibraryMove`). A move takes the work's items with it, under the target's profile; a
**copy** places the files again (reflink, else hardlink, else a copy; never a symlink, `move_item.keep_source`),
records each as a further path of the same file and gives the target the same items, unmonitored. Refused, with the
reason, when the target holds another media type, its maximum rating does not admit the work, it holds the work
already, or it has no root taking new files; a file another work also holds stays and refuses the plan.

## A name that is taken

Nothing is ever placed over another file. When a move, a rename or an import finds other content at a file's new name,
the file takes the next free number before its extension (`Name (1).mkv`, `Name (2).mkv`), its subtitles and nfo follow,
and the library records that name. The same content at the name counts as done for a move, and refuses an import as
already there. A file at a numbered name is not renamed or counted up while another file holds the name itself; once the
name is free the next rename gives it back. The number settles names only: whether a file is taken at all is decided by
the quality profile before anything is placed. If a move's file is no longer where the library saw it, the move fails
saying so; a rescan finds it again.
