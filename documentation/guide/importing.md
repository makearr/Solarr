# Import a folder

> **Level: 🟡 Advanced**, administrators. For connecting a Lidarr/Sonarr/Radarr instead, see
> [arr-import.md](../reference/arr-import.md).

**Files → Import**: point at any folder (one album, a whole collection, a messy download folder). Solarr works
out what is in it. Every import can be **reverted** from its session.

## The options (🟡)

| Option | Effect |
|---|---|
| **Preview first** | Places nothing until you commit from the review |
| **Library** | Limits the import to one library; *Best match* sends each folder to the library its files fit (below); *Decide later* keeps every folder waiting until you assign a library |
| **Add as a root instead of moving** | Makes the folder itself a root of that library, scanned where it is, instead of moving files out of it |
| **Add unrecognised folders** (off by default) | A folder no metadata source recognises still becomes an album, named by its tags or folder and marked **Unverified**. It is not searched for; commit it from the review with the right candidate and its files move onto the real album |
| **Import extra files** (each library's **File management → Importing**; on for TV, off for music) | Brings files with the listed extensions along: lyrics, cue sheets and logs beside an album, and in a TV library the subtitles named after an episode (`Show.S01E02.en.srt` becomes `Show - S01E02 - Title.en.srt`; subtitles in a release's `Subs/` folder follow the video they are named after, for every media type). Nothing already there is overwritten |

## Best match (🟡)

With no library chosen, each folder goes to a library of the kind of media its files are, read from the files
alone before anything is looked up. A video alone is offered, here and as a second reading, only to libraries that hold
video (film, series, scene, and a music library with music videos on), so its name is sent to no other provider:

| Files | Goes to |
|---|---|
| Sound only | Music; Audiobooks when one file is an `.m4b`, or when there is no music library |
| Ebook files only | Books |
| A video named as an episode (`S01E02`, an air date) | TV |
| A video named with a title and a year, or any other video | Movies (TV only when there is no movie library) |
| A video named `XXX`, or by its day as a scene is | Adult |

A folder the first library's lookup finds nothing for, or matches less surely than the auto-commit confidence, is offered, one library at a time, to the other kinds its files could be (film, series, scene, album, audiobook): up to three when nothing was found, only the best fitting one when the first library has candidates. The other library takes it only when its own match clears the auto-commit confidence and is better than a loose one (a near title, a year off by one, a series matched by episode numbers alone); anything less is neither added nor placed, and the folder stays with its first library's candidates. No match is placed on its clear lead alone before every other kind that could read the folder was asked; this holds for a chosen library too, where the folder waits if another kind reads it about as well. Where none of them is sure, their readings are pooled with the first library's and the clear-lead rule decides over the pool: the folder goes to the kind that is clearly ahead, else it waits with both readings, the other kind's marked and without a Confirm of its own. An import into a chosen library asks the other kinds for every held folder, also one its own lookup found nothing for, and shows what they read; it never places it there. A library scan weighs a doubtful file the same way, but never places or moves it as another kind: it waits in Review with both. A Podcasts or News library counts a show's name alone (the folder, the album tag, a directory listing of that name) as a loose match: it takes the folder only when the show's feed lists one of its files, the library already holds the show, or the files' tags mark them as podcast episodes (a feed guid, the podcast flag or genre) or name the show's author. A first import into such a library takes a show by its name at the default confidence, as before; raising the auto-commit confidence above 0.90 holds those folders in Review. The folder then shows the library that took it. Comic archives go to Comics, never to Books. A folder whose name claims its kind outright (a scene saying XXX) is never offered to another kind: a series or film sharing its words is a namesake.

Once a music album is identified, the libraries' [rules](libraries.md#which-library-does-a-work-go-in-) decide
among the music libraries: one already held goes to its library, a new one to the library whose rule fits its
genres or words.

Among several libraries of that kind, a library without rules or an age limit (the general one) comes before one
that has them (Anime, Kids), then the one with the higher priority. A folder whose files fit two kinds equally
waits for a library, as below; one that no library holds is skipped. Each folder in the review says which library
it went to, and reverting the session undoes every one of them. **Assign** on the session gives the waiting folders
a library afterwards.

### Series that share a name (🟡)

A series whose title carries a country or year the name lacks ("Show (US)", "Show (2017)") is one of several, so the
name alone does not place it: the file's episode must exist in it and its episode title or length agree, or a season of
files be there. Among several of one name, the one left after those that lack the episode or run another length is
taken; otherwise all are offered in Review. Downloads of one series' episodes are looked up together and get one answer.

## Items you do not have yet (🟡)

What arrives by itself, in a watched folder or as a download Solarr did not send, can belong to a film, series, album,
book or comic that is in no library. **Add unknown items** (Import, *How imports are judged*; on by default) then adds
it, **unmonitored**, to the folder's library or, with *Best match*, to the library its
[rules](libraries.md#which-library-does-a-work-go-in-) fit, and imports the file. Off, the folder waits in Review with
the library it would go to and the item found, and choosing it there adds it. A preview adds nothing, and reverting an
import removes only what that import created.

Each watched folder (**Files → Folders**) has a library or *Best match*, its own answer to adding unknown items, what
an added item is monitored for (nothing, everything, what comes out later, or the library's own choice) and, under
*Custom import method*, whether files are moved, copied or linked. A folder is only read once nothing in it has changed
for ten minutes, so a file still being written is left alone.

## Downloads Solarr did not send (🟡)

A download client has its own switch, **Import downloads Solarr did not send** (Settings, off by default). With it on,
what finishes in the client's category and was sent by you or another program is imported like a watched folder, to the
library it fits: copied or linked, never moved and never removed from the client. A category one of the connected
Lidarr, Sonarr, Radarr, Readarr or Whisparr uses is left alone, and while one of them cannot be asked nothing is taken.

## Archives (🟡)

A zip, rar or 7z (multipart sets as one, archives inside archives too) is opened into a workspace under the
cache folder, and its contents are inspected and committed exactly like a folder. A download that is only an
archive imports the same way. A folder's other files are imported beside what its archives hold; the archive
itself is no item, and a file that lies both loose and inside an archive is imported once.

An archive that cannot be opened (damaged, a volume missing, over the size limit) gets a skipped line of its own
saying why, and does not stop the rest.

A folder you pointed at keeps its archives until everything in them is in the library, then they move into a
`.solarr-recycle` folder inside it (deleted after a week by the next import of that folder). A read-only source
is never touched.

A comic issue that arrives as a folder of page images is packed into one cbz in the same workspace and imported
as that file; see [Comics](../reference/comics.md#folders-of-page-images).

## A single file without a folder (🟡)

A film, episode, book, track or archive lying directly in a watched download folder is an import of its own, and so is a
download that is one file. The subtitles named after it (`Film.de.srt` beside `Film.mkv`) go along; the other files of
the folder are left alone.

## A download that is not finished (🟢)

A watched folder's entry is imported once nothing in it has changed for ten minutes and it holds no file still being
written (`.part`, `.partial`, `.!qB`, `.!ut`, `.crdownload`, an `.aria2` control file). Such a file holds the whole
entry, since what is imported once is not looked at again; **Show contents** on the folder says which file it is. Finish
or delete it.

## A folder held for review (🟡)

- **Commit anyway** places it as its best match.
- **Identify as…**: search for the album or series the files are, pick it, and they are placed as that. This is
  also the way out for a folder nothing could identify. A MusicBrainz link or id pasted into the search names one
  album.
- **Match tracks** (music): the folder's files (length, format, bitrate) beside the album's tracks, each file with
  the track proposed for it. Drag a file onto a track, or pick the track on the file's row; **Recognise by audio**
  asks the sound of each file too (with an AcoustID key). A file whose length is more than 10 seconds off its track is
  marked. **Place** puts exactly the paired files into the library. The others, and any file that is no better than the
  one the library already has for its track, stay held as an entry of their own, and the
  download is not cleaned up while they wait: match them again, say what they are, or **Dismiss these files**, which
  ends the wait (a client that removes completed downloads then deletes them with the download). **Commit all** leaves
  them out. A folder already added as an unverified album is not matched this way.

All three need the folder to have a library: its session's, or the one Best match sent it to.

**Place all identified** takes every waiting entry matched at or above the import's confidence, whether to a search
result or to something the library already holds. **Commit all held** is offered on a Best match import too, once
every waiting entry has a library. An entry the import rules refuse says which rules.

In a TV library the episodes are read from the file names (`S01E02`, an air date, an absolute number). A series
the library does not hold yet is added first, and a file for an episode the library already has is left where it
is. **Commit anyway** on a held TV folder places it as its best guess only when that guess is at least 75% sure;
below that, name the series with **Identify as…** (a folder named by hand is easily guessed wrong).

## Files a scan could not identify (🟢)

They wait under the library's **Unidentified** page (**Library → Music → Unidentified**, or the TV equivalent in
[tv.md](tv.md#unidentified-files-)). Solarr asks again every night.

A file that belongs to another kind of library and lies in a folder that library does not have can be carried over:
open it, choose **Move to library**, preview, and **Move**. Its subtitles and other side files go along; it is copied
(or renamed on the same filesystem), checked, and only then removed from where it was. It waits there for you to place
it. One file at a time.

## Rules and internals (🔴)

[import-rules.md](../reference/import-rules.md), [music-identification.md](../internals/music-identification.md).

## Use a file you have

A missing track's row on an album's page has **Use a file I have** (administrator, music). Give a file's full path on
the server, or pick one the library holds by searching its album. The file is read, recognised by its audio where
possible, and shown beside the track with where the copy would go. **Copy it here** queues an import that copies it
into the album and puts it on the track; a file that looks like another track, or whose length is more than 10 seconds
off, needs **Use it anyway**. The file you chose stays where it is and the copy is a file of its own, with the tags the
original has (use **Retag** to change them). The import shows under Import, where it can be undone.

This import always copies (reflink where the disk can), whatever the transfer order says: the chosen file is never
moved or hardlinked. If a download gave the track a file in the meantime, or the copy would be no better than what the
album holds, nothing is placed and the import says so. A file that takes more than 45 seconds to read and recognise is
reported as not finished.

## Fix a wrong match

An album's page has **Fix a wrong match** (administrator, music). Search, or paste a MusicBrainz link or id; for a release MusicBrainz lacks, a Deezer album link
(with Deezer switched on as a source). The album
named is read first, so a bad id or a source that is down changes nothing. Then this album's files, and only these,
become that album's; nothing moves on disk. An interrupted run is finished by running it again on what is left. To undo
it, fix the match back.

## Correct what was found, then import

Every file an import found is a row: file, item, library, quality, language and why it waits. Change the library
in the row, or tick several rows (or "All waiting") and set library, quality, monitoring and what they are at once,
then import them. A row that cannot be imported stays held and says why in its last column, and the others still go.
A Best match import shows the libraries its files went to, and offers a library to assign only while a row still needs
one. "Monitoring" says what an item added by this import is watched for; choosing it above fills every row, and a row can be set on its own. A single row is still
identified, matched track by track or imported with its own buttons.

## Where to find it

Import is the first entry under Tasks. "Automatic" shows what watched folders and download clients brought in and
what waits for you; "Manual" is where you point at a folder yourself. The dashboard has an Import widget with the same.
