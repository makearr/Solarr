# Subtitles

Solarr keeps track of the subtitles of every video file and can fetch the ones a library wants, as Bazarr does. It
needs no extra container; it is part of the same process and the same web interface.

## What is known about a file

The probe reads each video's embedded subtitle streams and finds the subtitle files beside it
(`Name.en.srt`, `Name.de.forced.srt`, `Name.en.hi.srt`). Language, forced and hearing-impaired marks are stored per file
in `library.db` (`subtitle_track`), and the work page's Files tab shows them. `hi` beside a language marks subtitles for the
hearing impaired; alone (`Name.hi.srt`) it is Hindi. A video probed before this existed is
probed once more.

Two files of one language whose names do not tell them apart (`Name.en.srt`, `Name.en.2.srt`) are read: a file with
few cues over the running time (under three a minute) is taken as forced, one where a fair share of the cues describe
sounds in brackets or name speakers as one for the hearing impaired.

## What a library wants

Settings, Subtitles: per video library a profile of languages in order and the lowest score a downloaded subtitle may
have (default 60). A library with no profile, or one switched off, is left alone. The same page lists the videos that
still lack a wanted subtitle.

## Which kinds are kept

The video's target quality says so where the library has only a target, else its quality profile, for importing and for
downloading alike:

* Forced subtitles: **Keep** (default) takes them when a release or folder brings them, never searches for them and never
  counts them as missing; **Keep and search** also downloads them and lists them under Wanted; **Do not keep**. A manual
  search can always ask for forced ones.
* For the hearing impaired: **Only if there is no normal one** (default), **Prefer over the normal one**, **Keep** both,
  or **Do not keep**.

An import brings the files named after a video, or a season's `Subs` folder, and leaves out what the profile does not
keep: the Import page says which and why, and the files stay in the source. Files with the same content are brought
once. Two that nothing tells apart both come, the second numbered (`Name.en.2.srt`).

## Providers

OpenSubtitles.com (account: api key, user name, password), Subdl (api key) and Subsource (api key). Podnapisi (domain gone) and Addic7ed (needs a browser login) are not offered. Accounts are
stored encrypted in `settings.db`. Every call goes through the shared outbound client, so the address check, the pace
and the circuit breaker apply, and answers are kept six hours so asking for several languages costs one search.
Searches carry the work's IMDb and TMDb ids where a provider accepts them.

## Choosing

A candidate is refused when its language or forced mark does not fit, when the profile keeps no hearing-impaired ones and
it is one, or when the provider says
it belongs to another title, year or episode. The rest score out of 100: an exact file-hash match 40, the same release
group 20, source 12, resolution 8, title 10, year or episode 10. A source counts within its family (web download and
web rip; Blu-ray and its encodes; DVD; the broadcast captures), groups that share their masters count as one, and a hash
match is not believed when the subtitle's name states another family than the video's. A name of another cut (extended,
unrated, director's or final cut) loses 30. Without a hash match a perfect release match scores 60,
which is why 60 is the default minimum. Candidates of the kind the
profile asks for first rank above the others, and a downloaded subtitle of the other kind is replaced when one appears. Components are returned as data and shown in the manual search dialog.

## Fetching

* Manually: the work page's Files tab, "Find subtitles", lists every candidate with its score parts. Download writes the
  file beside the video; "Never this one" blocks it for that file.
* Automatically: after the probe measures new files, and nightly (Status, Schedule, "Fetch missing subtitles", off
  at startup), a bounded run (at most 15 downloads and 60 searches) fetches what the profiles want and resumes where
  the last run stopped. Safe mode skips it.

The file is written as `<video name>.<language>[.forced][.hi].<extension>`. That is the naming the mover already
carries along with a video, so a moved, renamed or recycled video takes its subtitles with it.
