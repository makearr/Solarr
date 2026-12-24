# Subtitles

Solarr keeps track of the subtitles of every video file and can fetch the ones a library wants, as Bazarr does. It
needs no extra container; it is part of the same process and the same web interface.

## What is known about a file

The probe reads each video's embedded subtitle streams and finds the subtitle files beside it
(`Name.en.srt`, `Name.de.forced.srt`, `Name.en.hi.srt`). Language, forced and hearing-impaired marks are stored per file
in `library.db` (`subtitle_track`), and the work page's Files tab shows them. `hi` beside a language marks subtitles for the
hearing impaired; alone (`Name.hi.srt`) it is Hindi. A video probed before this existed is
probed once more.

## What a library wants

Settings, Subtitles: per video library a profile of languages in order, how forced tracks count (not wanted, or also
wanted), how hearing-impaired tracks count (never, only, either) and the lowest score a downloaded subtitle may have
(default 60). A library with no profile, or one switched off, is left alone. The same page lists the videos that still
lack a wanted subtitle.

## Providers

OpenSubtitles.com (account: api key, user name, password), Subdl (api key) and Subsource (api key). Podnapisi (domain gone) and Addic7ed (needs a browser login) are not offered. Accounts are
stored encrypted in `settings.db`. Every call goes through the shared outbound client, so the address check, the pace
and the circuit breaker apply, and answers are kept six hours so asking for several languages costs one search.
Searches carry the work's IMDb and TMDb ids where a provider accepts them.

## Choosing

A candidate is refused when its language, forced mark or hearing-impaired mark does not fit, or when the provider says
it belongs to another title, year or episode. The rest score out of 100: an exact file-hash match 40, the same release
group 20, source 12, resolution 8, title 10, year or episode 10. Without a hash match a perfect release match scores 60,
which is why 60 is the default minimum. Components are returned as data and shown in the manual search dialog.

## Fetching

* Manually: the work page's Files tab, "Find subtitles", lists every candidate with its score parts. Download writes the
  file beside the video; "Never this one" blocks it for that file.
* Automatically: after the probe measures new files, and nightly (Settings, Scheduler, "Fetch missing subtitles", off
  at startup), a bounded run (at most 15 downloads and 60 searches) fetches what the profiles want and resumes where
  the last run stopped. Safe mode skips it.

The file is written as `<video name>.<language>[.forced][.hi].<extension>`. That is the naming the mover already
carries along with a video, so a moved, renamed or recycled video takes its subtitles with it.
