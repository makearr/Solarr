# Changelog

Changes since the last release; earlier releases are on the [GitHub releases page](https://github.com/makearr/Solarr/releases) and in the git history. Version is `YYYY.MM.R.BBBB` (year.month.release.build); see `documentation/contributing/versioning.md`.

## Unreleased

- Whisparr's monitored performers and studios, and Radarr's "TMDb person" lists, become follows and favorites and stay in step after an import; with "Send back", your follows and unfollows of performers and studios go to Whisparr. Older follows are never sent, nothing is sent in safe mode, and each connection can switch it off.
- Following a person now works in Movies too, and in series, anime and documentary libraries it adds their whole filmography unless you leave the older works out; the preview says how many. A library of one kind takes only its kind, one dialog can follow into several film and series libraries, and the follow button is only offered where a follow can work.
- Two or more works can be merged by hand: "Merge with..." on a work's page, or tick them in a library and press Merge; you pick which one stays, see what moves first, and can undo it there.
- A work the sources list twice (a scene once per shop, two entries for one album or book) is merged by itself when title, cast, year and length agree, though shops differ in dates, studios, tags and descriptions; the kept one gets the casts and tags of both and the better description. Doubtful pairs are listed on the Duplicates page, strongest first, to merge or mark "Not the same", one by one or all of a library and reason after a preview. Every merge can be undone. Two albums of one name held without year or form are looked up first, so a single and its album are not joined.
- An own Discover row can add its new matches to its library by itself (Customize, the row's menu): limit per day, minimum rating, search on add, preview before it is switched on, and "Added by rows" with what each added and Undo. Off until you switch it on.
- Discover can show rows you build yourself (Customize, New row): by genre, years, language, country, rating and votes, person, studio, streaming service, "because you have" a title, ordered by popularity, rating, date or box office, with ready-made starts for In cinemas, Box office, Hidden gems, new seasons of series you have and anniversaries; series rows can also be narrowed to a TV network you already hold series from. Each library offers what its sources can answer.
- Discover's page of all libraries takes titles from the libraries in turn, so one or two large ones no longer fill it. Under Customize each library can be given more turns or left out.
- A file whose new name already holds something else is placed as "Name (1)", "Name (2)" and so on (moves, renames and imports, subtitles and nfo follow); nothing is overwritten, and an upgrade kept beside its file takes a number instead of "[upgrade]". A rename gives such a file its own name once that is free. A move whose file was renamed or removed in the meantime says that, not that the destination is occupied.
- A collection's list and its own page count the same: works held plus works lacked. The counts are filled in for every collection in the background, not only once its page was opened; until one is counted it says only what you hold.
- Discover has a Customize button like the dashboard's, on the page for all libraries and on each library's: drag its rows into order, take rows off and add them back. Saved per user and page.
- Wrong library: "This is the right library" (before: "Keep here") also works for ticked works or a whole group at once, and the decisions are listed and can be taken back.
- Files has its own Duplicates and Wrong library tabs, the same pages as under Review.
- Every library list (titles, artists and albums, people, studios and labels, collections) has a Customize button: poster size, what shows under a poster, the view and order it opens in, density, table columns and what a click does, saved per user, for one library or all. It replaces the poster options, column and detail panel buttons and the "show a title beside the list" switch under Settings.
- A click on a title in a library now opens it. The overview at the side is a choice under Customize.
- Review: picking a suggested book that only Hardcover knows no longer fails with "That book could not be applied". It is looked up by its ISBN or Hardcover id, and while no source answers it is added with the title, author and year shown and completed within a day. A pick that still fails says why.
- Charts of library sizes, item and file counts, conversion totals, cache sizes and folder watches keep the last known figure while nothing was measured, instead of dropping to zero.
- The default dashboard is rearranged: Coming soon and Suggested for you stand above Requests (new on the default page), Import and Duplicates, and Library growth shares the last row with Nodes, Federation and Storage. A dashboard you arranged yourself stays as it is.
- Import lists can be limited by votes, rating, runtime, age rating and original language; the preview shows what is held back and what could not be checked. Music lists have no limits.
- A film in several languages no longer gets one of them at random as its original language: TMDB's is used (at each film's next refresh). The same holds for a book's language.
- A provider's picture that cannot be loaded leaves an empty space instead of a broken picture sign.
- The quality profile editor (films and series) can add the release groups TRaSH Guides ranks first, and rank x265 in HD without HDR below an equal release. Both are off until you pick them.
- A book or comic series an alias list names wins over another literally called that, when the literal one is in a language you do not want (for comics, a language its metadata source states).
- More book releases that are not the book are refused: "Title V" for the first of a series, "The Secrets of <author>'s <title>", and "<Title> Chronicles" bundles written with "by <author>", in scene style or with "Complete".
- A book or audiobook release that names another of the author's titles in a part of its own ("Author - Other Title - Title") is refused; a series, subtitle or series position beside the title is not mistaken for one.
- The Deutsche Nationalbibliothek is a new source for German-language books and audiobooks, with ISBNs, publishers, translators and narrators. It needs no key; tick it under Settings → Metadata.
- Audiobooks can have preferred narrators: the book's page lists the recordings and their readers, a release by a chosen one ranks first, and a book you have with another reader is replaced when yours turns up (the old files go to the recycle bin; reverting that import brings them back).
- A book takes the earliest year of first publication and the fullest description any of its sources has, not the first source's.
- Authors are sorted by surname, with "Jr." and "III" kept last and "van", "von", "de" or "Le" kept with the surname (at each book's next refresh), and titles sort without the article of their own language ("Die", "Le", "El").
- Two spellings of one author ("J. K. Marrow", "JK Marrow") become one person at a refresh; the merge can be undone.
- The add search for books and audiobooks lists summaries, study guides, analyses and companions below the books, unless you ask for one.
- Music: an alias list limited to one library is used when that library's music is identified.
- Comics: a scanned file whose number no issue carries (a "v01" of a series numbered 1, 2, 3) shows its series as the suggestion in Review.
- Comics: a publisher can be followed (from its page): every series whose first issue comics.org lists under it or one of its imprints is added. Imprints can be left out per follow, and are shown on the publisher's page.
- Comics: Calendar > Pull list shows each week's new releases from comics.org by publisher, with Add on every series you do not have. comics.org is filled in by volunteers: past weeks fill over some weeks and coming weeks are nearly empty.
- Comics: when comics.org has no requests left, scanned files wait and are identified by themselves once it may be asked again, instead of showing as not found or leaving a series with issues missing. Status and Settings > Metadata say how many series wait and until when, and Solarr asks comics.org far less for each series.
- Comics: an optional comics.org account (Settings > Metadata > Grand Comics Database, with a test button) raises what may be asked from 30 requests an hour to thousands a day; if comics.org refuses it, Solarr asks without it.
- Comics: where several series share a title and year, the publisher or imprint a file, its metadata or a folder above it names picks between them instead of leaving the file in Review.
- Comics: where comics.org lists a title's single issues and its collected books as two series, a file with an issue number goes to the issues and one saying "v01", TPB, Omnibus or Collected to the books.
- An audiobook found in several readings of one title and author takes the known one (a person's voice, unabridged, far more ratings), and files that play far longer or shorter than the found reading wait in Review.
- A book or audiobook search also refuses sets named in other languages ("Colección Completa", "6 tomos", "L'Intégrale"), a "Chronicles" bundle, encyclopedias, companions, biographies and "secrets of" books, the comic adaptation, and a volume in roman numerals.
- A book search also refuses another book of the author or series when the library does not hold it ("Title Reborn" for "Title"): the author's and the series' other titles are kept at each refresh.
- Alias lists now also help with titles you do not have yet: a file or folder that goes by a listed other name (a stylised spelling, a romanised title, a pen name) is searched under the listed name too and recognised as that title, unless the name is shared or is another title's own.
- Comic search no longer answers with an unrelated thing's name when it looks up how a run-together title is spelt.
- Adding a comic series answers much faster: the sources are asked at once, and comics.org is read only as far as the series of the asked name go.
- An alias list shows that it was read as soon as it was, and a folded download folder says how many entries wait for a file still being written.
- Film and series names that carry a language before the year or episode ("Title German DL 1927") are also read without it.
- A book or audiobook release saying its language (`-DE-`, "German") is judged by the language profile, and an abridged reading ranks behind a whole one.
- An audiobook release far too small for the book's length (a sample or a single part) is listed as refused.
- A book search also asks for a translated title and one pen name together with the author.
- Video tracks and video discs of a release are no longer counted as missing tracks of the album.
- Book and audiobook names joined by hyphens alone (`Author-Title-AUDIOBOOK-WEB-2020-GRP`), a posted file's usenet subject and hyphenated or 10-digit ISBNs are read.
- A title written another way is recognised: "Book Two" and "Book 2", "Pt. II" and "Part 2", "Vol." and "Volume", "Mister" and "Mr", umlauts written out ("ue"), "L.Title" for "L'Title", and a book without the author's name in front of it.
- More audio quality spellings are read from music release names (`WEBFLAC`, `FLAC24bit`, `FLAC_24_bit`, `Ogg-Vorbis Q10`, `@320`, WavPack, `[M4A-256]` as AAC), and tracker tags, ruTracker genre heads and "Discografia Completa" no longer end up in the album title.
- A book search refuses another book of the series or author that carries the wanted title ("Title 3", "Title Rising"), and ranks a release whose title says more than the book's behind an exact one.
- A book or audiobook search uses the author's other names, from its source and from the alias lists (a pen name, another spelling), and reads "Marrow, J.K.", "JK Marrow" and "J. K. Marrow" as one writer; a release by another writer of the same surname is listed as refused.
- A book or audiobook search no longer takes a multi-book pack, a summary or study guide, a single disc, part or file, or a film of the book for the book; such a release is listed as refused with the reason and can still be sent.
- Release names written with long dashes (`Artist – Album`) or with character codes (`&amp;`, `&#039;`) are read like any other, by every media type.
- An audiobook ripped into `CD1`, `Disc 2` folders keeps its folder's title, and a folder numbered `01 - Title` is no longer read as written by "01".
- A film or episode whose title happens to hold a studio's name is no longer suggested for the adult library.
- A video whose file and folder names say nothing is identified by the title stored inside it.
- Subtitle scoring treats web download and web rip (and Blu-ray encodes) alike, knows sister release groups, marks down another cut and distrusts a hash match of another source.
- A name TheXEM gives one season of a series ("Title Sequel - 03") is read as that season's episodes, from the next refresh on.
- A scene release is recognised by another name of its studio or of a performer.
- Titles with accents or umlauts are also searched for without them, and a series named "The …" also without its article.
- A scene's own code ("ABC-123", "FC2-PPV-123456") in a file or release name now finds the scene, in searches, feeds and imports; a similar-looking picture match of a scene of another length says so in Review and ranks lower.
- Adult releases that write their date in other ways ("Studio - Performer - Title (June 24, 2025)", "[Studio] 18.02.01 - ...", day first, month in words) are now matched by date.
- Series releases numbered as current Sonarr reads them are recognised: three-digit seasons (S101E01-E02, S093E081), "(S05E06-08 of 24)", "S01-S04" and Temporada packs, four-digit anime batches, "31st Jan 2025" dailies and "EP171".
- More audio languages are read from release names (FRA, GER-DE, JPN, KOR, a trailing VFF, Tamil, Telugu, Persian and others), and a list of subtitle languages no longer counts as audio.
- More quality spellings are read: MBluRay, UHDBD, UHD2BD, UHDBDRip, "[Bluray1080p]", "Hybrid.WEB.DV", "WEB-DL 4k".
- Many more release groups are read as Sonarr and Radarr read them (QxR, TAoE, YTS, YIFY, groups with accented names), and words such as "bit" or "Rip" are no longer taken for one.
- Obfuscated release and file names (hashes, "abc.xyz") are no longer read as titles by the film, book and music readers, as the series reader already did; a film file named so takes its folder's name.
- Comic and manga names written with dots and a bracket (`Title.005.(2016).cbz`) are read: the issue was lost.
- Usenet comic releases (`Title.008.2025.HYBRID.COMIC.eBook-GRP`), a publisher or reading-order number before the series (`Marvel-Title.003...`, `059 - Title 008`) and "No 08" are read; such releases matched nothing before.
- Many more comic and manga names are read: a story title after the issue number, "03 of 06", "Issue 3", "Ep. 014", "Tome 3", cover dates, a run named by its year, names joined by `_` or `-`.
- Volume and chapter words in Japanese, Chinese, Korean, Russian and Thai (`第23巻`, `106화`, `Том 1 Глава 3`) are read.
- The Grand Comics Database is used through both of its APIs: a search you make lists the series of that very name first, with publisher and issue count. Its newer API allows only 30 requests an hour, so scans rely on the older one and keep a share of the hour for your searches; when it is used up, searching and adding keep working, with issues then read one at a time, 60 per refresh.
- A comic search for one word no source knows (`xmen`) is tried again as Wikidata writes it (`X-Men`).
- A collected run whose issues are titled "Volume 1", "Book 2" takes files and releases numbered `v01`, `v02`; they matched no issue before.
- A comics library organised by Mylar or Kapowarr is matched by id: the folder's `series.json`, `cvinfo` or `[cv-123]` tag, and AniList, MyAnimeList and MangaDex addresses in a file's ComicInfo.
- ComicInfo `Format` (an annual's "Number 1" is no longer issue 1) and `LocalizedSeries` are used; a comic release saying "(French)" or "(Digital-FR)" is judged by the language profile.
- A watched download folder no longer imports a download that still holds a file being written (`.part`, `.!qB`, `.crdownload`, aria2 control files), however long ago it changed; the folder's contents say which file holds it.
- A series whose name ends in a year-like number ("Title 2077") is no longer read as "Title" of that year, so its releases and files are found.
- A multiplication sign in a title (`×`) matches the "x" releases write, for every media type.
- Film names with the edition before the year ("Title EXTENDED 2013", "Title IMAX 2018"), German release tails ("German DL AC3") and fansub names with a group tag, "v2" or a cut-off "[BD" are read as the film.
- **Block lists** (Settings > Block lists): releases are refused by source, word, release group or pattern, for every media type. Solarr ships a list (for films and series: camera recordings, telesyncs, telecines, workprints, screeners, regional releases, whole discs, 3D, upscaled and hardcoded-subtitle releases; for books: summaries and study guides; samplers, karaoke and tribute recordings; passwords and program files) and, as a second list that is off until you turn it on, low-quality release groups, which also refuses common small encodes such as YTS; add your own entries in the browser, or lists from a web address or a file, and switch a single entry off. Words count only outside the title you want, a quality profile can take an entry under "Also accept", sending by hand stays possible, and files already in a library are not touched.
- The settings export and import now carry the alias and block lists and the entries you typed into them.
- The Alias lists page shows every list's names merged, one row for a name whatever media types it is listed for, with their lists, and takes entries of your own (add, edit, remove, import by paste, export).
- The Import page's "Place all identified" also takes entries matched to something the library already holds, a Best match import offers "Commit all held" once every waiting entry has a library, a matched entry shows its file name under File and its linked title under Item, and files left behind are named without their folders (the full paths on hover).
- An import refused by the import rules says why in words, each rule once, instead of "tv: refused by the import rules: sample, sample"; confirming a single such entry says the same instead of "internal error".
- An add search lists the series, film or artist of the very name first, then names beginning with it; comic searches no longer bury "Spider-Man" under other titles.
- Films, series and albums are no longer suggested for the adult library because a title holds a studio's name: a studio alone claims nothing a metadata source already identified, and a one-word studio counts only where a release puts it ("Studio - Title", "Studio.YY.MM.DD", a folder of that name).
- The Review badge and "Wrong library" count each suggestion once; a library of several kinds counted it once per kind.
- The Lidarr import preview shows the artists at once and counts the albums behind them, with the number read so far; the import can be started without waiting.
- An upgrade is searched once the item's own oldest file is old enough; a new episode or track elsewhere in the same work no longer puts it off.
- **Automatic searching pauses while every download client is full** (its "Downloads at once"), and says so; RSS and manual searches go on.
- An adult file named "Series - Title" is recognised when the words before the dash are another name the sources give the studio.
- A series' original name from TMDB is kept also when TMDB lists it under another title or year, so a search and a scan find it by that name.
- **A series named in another language is placed by itself** when it is the only series called so, every metadata source answered and it has every episode the files name; with an episode it does not have it waits in Review, however far it leads. An import names the videos it left in the source, and why.
- **Audio without tags is recognised faster**: up to ten fingerprints go to AcoustID in one request instead of one each, imports included, and an answer is not asked for twice in a run. A wrong AcoustID key now stops after one request and shows on the provider as a refused key.
- **A held problem that solves itself closes itself**: it is kept under Fixed as "Went away by itself" with the date.
- **Forced and hearing-impaired subtitles are chosen with the quality** (the target quality of a library that has only one, else the quality profile), for imports and downloads alike: keep forced ones, keep and also search for them, or do not keep them; keep, drop, prefer or only take hearing-impaired ones when a language has no other. The two settings under Settings > Subtitles are gone (their values move there). Two files of one language are told apart by name, then by content, identical ones come once, and the Import page names what was left in the source. Forced subtitles are searched for only where the profile says Keep and search (libraries that asked for them before keep doing so).
- **A season is no longer held up by a scene or film of the same name**: when the files are named as episodes, a work of another media type that only shares the title is listed as a weaker suggestion, and neither blocks the import nor takes the season into its own library with Best match.
- **Units of a Best match import can be imported together** from Review: selecting several no longer answers that the import has no library, each goes to the library it was matched for.
- **Subtitles numbered by track come along**: `Subs/2_English.srt` beside a film, and `Subs/<episode>/2_English.srt` for the episodes of a season, are placed under the video's new name.
- Importing by hand onto a file that is already there says so, with its path, instead of "internal error"; a unit that brought nothing is refused in its own media type's words.
- A download folder holding one video brings its subtitles and extras with it.
- A unit matched by an earlier correction shows the title it goes to.
- A title's link from a person's page or an artist search no longer opens a page with an error: series cards are read as series, and artists and performers show what the search knows, with Add.
- Match details on the Import page name their columns for the media at hand and keep the confidence in view.
- Importing a held folder of several files by hand (a season, a film in two parts) no longer fails with "re-walk found 2 unit(s)", and takes the folder's subtitles and artwork along.
- A series the provider found by a translated name no longer sinks below unrelated suggestions: its first hits are compared by their titles in other languages, and its top answer stays among the first three.
- A series folder named in another language is compared with the other titles of the best few search results.
- A comic nothing is found for is looked up again with its words split, joined or hyphenated the other way ("Lampman", "Lamp Man", "Lamp-Man"; up to three more searches), and "Facsimile Edition" is no longer read as part of the series' name.
- A disc folder with a date or title after a comma ("CD 1, ...") belongs to its album folder.
- A self-titled album is no longer matched to "Artist - Artist Anthology", "... Greatest Hits", "... Live" and the like, neither by the release search nor by an import.
- A second copy of a track ("(1)") no longer counts as an extra track when an album is matched.
- A film named in another language than its listed title is looked up by the other titles of the best few search results.
- A file named only with the last words of a film's title is no longer placed as that film: it is offered for review unless its length is the film's.
- Music folder names with "BOXSET", a closing list of formats or "&amp;" for "&" are searched by the album's own name, and a film named with "The Movie" before its subtitle is found.
- A change Solarr holds back (title changed, episodes lost, file moved to another title) always shows under Review > Problems with what is held now, also when an earlier one had just been answered.
- **Series that share a name are no longer guessed**: "Show S01E01" is not placed on "Show (IL)" or another marked namesake by its name alone; the episode, its title and the file's length decide, and episodes of one series imported together get one answer.
- The percentage beside a suggestion in Review now says how well it matches the name, not how high the metadata source listed it.
- Music folder names with "BOXSET", a closing list of formats or HTML codes like "&amp;" are searched by the album's own name, and a film named with "The Movie" before its subtitle is found.
- While an import is still identifying, its items are no longer counted as "queued": the session says "identified 12 of 106", and the status bar and the rate count only what is done.
- Comics are recognised better from their names: the year is read as the issue's where the number shows it ("Title 190 1979" is the long run begun years earlier), a series begun after the file's year no longer competes, a leading "The" makes no difference, and a folder holding issues of two series is imported as two.
- **A promo is not the film**: a release, download or library file whose name goes on after a film's title ("... A Special Look", "Teaser", "Trailer") is offered for review instead of being placed as the film, unless its length fits.
- **A name said twice is one work**: "Title Other Title", "Title AKA Other Title" or a title followed by "The Final Season" is read as that work, using the titles of your alias lists.
- Accepting a change under Review > Problems no longer talks about recycling files, and an accepted or refreshed series or film takes the new year along with the new title.
- Correcting a match no longer learns the name of the folder you imported from or keep releases in (a correction in "downloads/movies" could make "movies" mean that film); only the folder that is the release itself is learned. A match taken from an earlier correction now says so.
- A metadata source that stops answering (rate limit, outage) no longer reads as "nothing found": Review says which source was silent and until when, and those items are matched again by themselves once it is back. Nothing you decided in the meantime is overwritten.
- A Best match import and a library scan ask only libraries that hold video about a video file: it is no longer searched as an audiobook, ebook or comic, or in a music library without music videos. That is faster and sends the file name to fewer services.
- The quality step of the setup assistant shows the name of the program you come from instead of a literal "{app}".
- Importing a folder with loose files and archives takes both: a single archive no longer hides the books, comics and other files lying beside it. A file that is also inside an archive is imported once, and an archive that cannot be opened is listed with the reason while the others are imported.
- A download folder holding two different films, scenes or ebooks is imported as two, also with Best match: it is no longer taken for whichever file is largest. Samples, extras, disc parts and other editions stay together.
- A file named by a bare number ("07.mkv") outside a season folder is no longer assumed to be episode 7 across all seasons of a series that has several and is not anime: the other files beside it or its length pick the season, else it waits in Review with the choices.
- A music download whose files carry no track numbers, titles or artist is read with the folder's .cue sheet or .m3u playlist.
- "Title 13 - 041" is read as episode 41 of "Title 13", no longer as episodes 13 to 41.
- A release that is not what its name says (fewer lines than "1080p", another codec) never replaces a file on the strength of the name: it is ranked by what was measured, and the file list marks it "Not what its name says" with both values. A bitrate unusually small for a Blu-ray or WEB-DL is only noted.
- A scene named "Studio - Title", without brackets or a date, is now recognised when that studio lists the title.
- A comic archive named by its number alone ("007.cbz" in the series' folder) is now recognised as that issue.
- Interactive search shows how each release was named: its convention (scene, P2P, fansub, disc or remux, music scene, web), group, PROPER/REPACK or version, episode range, edition and cut. A later revision (a second repack, a v3) now wins over an earlier one of the same quality when the library prefers propers, and a release group spelled two ways is learned as one.
- A series release is no longer taken for "Amber Hall (US)" when you also hold "Amber Hall" and the release says only that; music releases with a barcode after the title ("3984.21218.2") are matched.
- An episode file with no number in its name, inside a season folder, is no longer placed on the episode numbered like the season: it is matched by its episode title, and waits in Review when there is none.
- A book or audiobook search no longer takes another book of the same series for the wanted one ("Ember Roads: Flame" for "Ember Roads: Inferno").
- A scene release folder is read better: an .nfo under any name identifies the film when it is the folder's only one, and an episode file named by initials is matched by the folder's series name.
- **A season said in words finds its show** ("Show XV The Farewell Season 1080p"): it is offered in Review. Quality words such as 1080p no longer make two titles look related, and a very weak guess of another media type is not offered.
- **A copy of a track no longer tears an album apart**: a "song(1)" or "song - Copy" beside its original stays in the same folder's import, and both files are kept under two names.
- **Untagged music folders are looked up by the release's name**: a "FLAC", "MP3" or "CD 1" subfolder no longer stands for the album, and a search that finds nothing is asked again without the year or bitrate behind the title, or by the title alone for the same artist written with other punctuation.
- **A book file called just "01.epub"** under "Author/07 - Title/" is now recognised by its folders.
- **Fewer wrong releases, more right ones** in searches: a music release lacking a word of the album ("Live", "Era") or a book numbered as another part is refused; catalogue numbers and a year in the album's own title no longer hide a music release; scene listings written "[Studio] 2020-05-14 Title" are recognised; a scene's fifth part is no longer taken for the unnumbered scene, and "Site - Title" is read under a network's name; comic issues of a long-running series are no longer refused for their cover year, or for a left-out "The" or a download site's tag in the name.
- **A folder that only sorts files is no title**: a download in a folder such as "a" or "downloads" is looked up by its file's own name, by every media type and the look across types, and an adult library searches the title of a release name rather than the whole name with resolution and group.
- **Fuzzy search**: when a search finds nothing you would take, releases with a split or differently numbered title (films and series: also a mistyped one) are read again, and the indexers are asked up to three more times with shorter titles. For films, series, music, books, audiobooks and comics. Such a release says so under its reasons; a different year or sequel number is still refused. On by default, one switch per library under Settings, Searching (the switch was on no page before). The add search works the same way: when nothing answers what you typed, it asks without the year, the subtitle or the article, and each result says which words found it. A mistyped or overlong title is first compared with the names Solarr already has (your library, the alias lists), and the sources are asked for the title it resembles; the whole attempt stops after about six seconds.
- Comic issues inside a volume folder ("Volume 01 (1963)") are matched by the series' year, not the issue's cover year, so far more of an existing comic library is recognised. "The Series" at the end of a name no longer hides a title you hold.
- A series folder named by one of a series' other names, with its year, is now matched to the series you hold, when no series is called that itself.
- A library scan and an import now find a title you hold when the name writes it differently: split or joined words ("Night Jar"), "G.I." or "GI", "III" or "3", "Zwölf" or "Zwoelf", a left-out "the", "movie" or "part". Only when nothing matched as written, only if exactly one work reads that way, and never across a different year or sequel number.
- **Comic publishers are recognised by their short names and imprints**: "DC" is "DC Comics", an imprint counts as its publisher, and the same series listed by two providers under either is no longer sent to review as two.
- **A default alias list ships with Solarr**: other titles of films, series and comics, other names of music artists and labels, authors' pen names and the comic publishers' names and imprints, used from the first start. Turn it off on Settings > Alias lists; a list of your own wins over it. Lists can now also name studios, labels, publishers and networks.
- More spellings of genres ("synthpop", "triphop", "d&b", "scifi") land on the built-in genre, and many more streaming service tags are read from release names.
- **Alias lists** (Settings > Alias lists): add the other names titles go by from a web address, a file (JSON or CSV) or the AniDB and IMDb title dumps, per library, read again on a schedule, with a report of skipped lines and an export of the library's own names. Listed names are used to recognise files and releases and to build searches, also when adding something new by another of its names; a name shared by several works never decides alone. The AniDB and IMDb dumps are under their owners' non-commercial terms and stay off until you turn them on.
- A refresh can no longer quietly turn a title into another one or drop a large part of a series: such a change to a title with files waits in **Review > Problems** with the old and new values, to **Accept** or **Keep old**. The daily library check also lists impossible years and files whose length does not fit their title.
- A rescan that reads a file you already hold as another title (another series, film or album) now leaves it where it is and lists both under **Review > Problems**, to **Accept** (only that file moves, and it can be undone) or **Keep old**. The daily library check also lists episodes and comic issues dated before 1870 or more than ten years ahead.
- A file that could be one of several titles is now settled by what lies beside it: one that belongs to the same series or franchise, or is by the same author or studio, as a title recognised in the same folder is preferred, and placed when that makes it clear. Another issue or season of a series, or the audiobook beside its book, counts too, and in a music library so does the artist of the albums beside a folder.
- **Solarr learns from your corrections.** Naming a file in Review or on the Import screen, fixing a wrong match, unmatching a folder or sending a release you picked in a search is remembered for that library: the same name, or the next release named like it, is matched your way (a corrected name with its year covers other releases of that film too). **Settings > Learned** lists every rule, where it came from and how often it was used; any can be undone, and a rule for all libraries is only suggested for you to confirm.
- Your corrections also apply when a music library is scanned. Taking one episode or issue off a series now refuses just that file name (when it is scanned and when a download brings it), not the series' other files, and a correction of an album folder is tied to its artist's folder, so another artist's folder of the same name is left alone. Typing the issue number for a comic file in Review now places it there (it was ignored), and the series' other files numbered the same way follow.
- Placing a series file on another episode than its name says now numbers that release group's other files the same way; a source preference is suggested per kind of name (dated, numbered, by title); and a corrected "Artist - Album" name whose artist is written differently suggests that spelling as another name of the artist. All of it is listed and undone under **Settings > Learned**.
- **Other names of labels, studios and collections** are kept from MusicBrainz, Stash-box servers and TMDB: the label and studio lists and the collections filter find them by these names too. A background task reads the films, series, comics, scenes and labels already in the library once more for the names earlier builds did not keep.
- On the Import screen each suggested title now says **what agreed and what differed** (title, date, author or studio, length).
- A film whose name has the **wrong year** is now recognised when the file runs as long as the one film of that title does.
- More of the other names providers list are now kept: TheTVDB's translated film titles and other series names, ComicVine volume aliases, and the alternative titles of MyAnimeList and Kitsu. Files and releases named that way are recognised.
- More film releases are recognised: names with a site in front ("www.site.org - ", "[site.to]"), a year in brackets followed by a comma ("[1977, BDRip]") and films released with their extras ("+ Extras").
- Custom filters can name a file's **path** (lists of works and of people, and people also by **size on disk**), and a series list its **next** and **previous airing** (before or after a day, in or not in the next or last days). Lidarr's and Sonarr's saved filters using these are now taken over.
- Music naming knows more: **{Album Disambiguation}**, **{Artist MbId}**, **{MediaInfo AudioChannels}**, **{MediaInfo AudioBitsPerSample}**, **{MediaInfo AudioSampleRate}** and **{Quality Title}**, so a Lidarr naming format that uses them is taken over whole. A newly imported file is measured before it is named when the format asks for it, and **{Track ArtistName}** is now filled at import too, not only when renaming.
- Wanted has a **Near misses** list: the items whose search found releases that were all refused, each with the three closest to being taken, why each was refused, and **Send anyway**. That button now also stands beside every refused or held-back release in interactive search.
- A box set (more than four and a half times the tracks of the same album's smallest edition) is no longer chosen as an album's edition by itself, unless your files can only be the box set.
- Followed artists also get releases **Discogs** lists and MusicBrainz lacks, beside Deezer (needs your Discogs token under Metadata sources). A release both list appears once; the mark now reads **Not on MusicBrainz**.
- Music libraries know the composer: an album list column, sort and filter **Composer**, and on an artist's page the order **Composer** (surname first, then year).
- Renaming now works when files take each other's names (two episodes swapping places, or a longer round), which used to end with "destination is occupied": the files move in turn, one waiting under a temporary name in its own folder, and their subtitles go with them.
- The music **Names** setting now applies wherever an artist's name is shown, not only in tags, file names and the album page: lists, search, credits and artist pages show and sort by the chosen form. Artists of albums you only want are included. Every spelling stays searchable, the artist page keeps the original, and switching back restores it.
- Changing a series's numbering (DVD, TMDB and other orders) now renames its files in the same step: the preview lists every new name, and a checkbox leaves the names as they are.
- TV releases and files numbered the way TMDB, TVmaze or a DVD list counts are understood without switching the series's numbering, and anime releases named after one part of a show count within that part. The series' own order now always wins where it has the episode aired (also against its DVD order, which used to hold such releases in Review); other numberings only count for numbers it lacks, or when the episode title or date shows them.
- The preview of a *Arr import no longer counts follows for items in root folders that no library uses.
- An account created with `solarr user add` while Solarr runs can sign in right away, without a restart.
- Making thumbnails of very large pictures can no longer take gigabytes of memory at once: big ones are made one after another.
- The settings export (YAML) now carries every stored setting and each root folder's policy (read only, renaming, free space kept), so an import restores them too. Keys and passwords are never exported.
- A quality profile's waiting time before an upgrade, and its limit of upgrades per week, now hold for releases from RSS feeds and every automatic search. A release that brings something missing is never held, a proper or repack of the same quality does not wait, a search you start yourself is not held, and a held release says why.
- Whenever work is held back (safe mode, Solarr mode, paused tasks, a full or paused download client, a failing provider, no free space, a switched-off node or paired instance with work waiting) a warning says what, why and when it resumes. Such warnings can be dismissed until they happen again.
- A stop (crash or restart) at the moment an import records what it placed can no longer leave files in the library looking unimported.
- The Import page of a Best match import says which libraries its files went to, and asks you to assign one only while something still needs one.
- Placing several held items at once says on each one that could not be placed why (already there, too weak a guess, no root folder ...), and "Place all identified" no longer stops at the first of them.
- A file that was renamed or moved by hand is shown under the name it has now: pages no longer show the old, missing path while the new one is right there.
- A podcast or news show is added to the library only when an import places one of its episodes: looking at a download (also a preview, or a library of another type asking) no longer leaves an empty show behind. Placing an episode shared by two series is undone after a stop like any import, instead of reading as "already there".
- **An import cut short by a crash or restart is undone at the next start**: files it had already placed are taken out of the library, moved ones go back to the download folder, and the download can be imported and reverted as usual. A file that is not provably the import's own is never touched. Upgrading adds two tables to the library database (0150).
- Album covers are also taken from the cover.jpg or folder.jpg in the album folder (first in the order on new installs; add it under a music library's cover sources otherwise), and from any track's embedded picture, not only the first.
- Albums left without an artist after a metadata refresh, and followed albums that never got their type and genres, are now filled in by the next runs.
- A folder recognised from its audio that fits two editions of an album about equally now takes the edition AcoustID knows most of its files from.
- Release names are read better: a genre tag in front, a date in brackets, audiophile pressing codes (MFSL, XRCD), "wav+mp3" and a group glued behind an edition bracket no longer end up in the album title.
- Albums are searched for and recognised under their other names too (translations, former titles), and a release or folder using one is no longer turned down for differing from the main title.
- Music files tagged with an ISRC are placed on their track by it even without MusicBrainz ids; albums keep their tracks' ISRCs from the next metadata refresh.
- A search that found nothing at a metadata provider is asked again after 12 hours instead of being remembered for a week or longer.
- "Send now" for monitoring back no longer breaks off on a large Chaptarr: only linked items are read, it runs in the background and the connection shows the result. A Chaptarr import shows how many authors it has read.
- A file from a paired instance that the import refuses now ends as failed with the reason, instead of showing "importing" for ever.
- The list of running conversions shows those made on another node too, with the node's name, engine and progress.
- Cold storage checks before every removal that the other instance really holds a second file, with a small file written beside yours that it must not see; its preview applies the same check and says why nothing would leave.
- A copy of a library is no longer taken for the shared folder, by worker nodes or paired instances: a folder counts as the same only when a file written there just now is seen. Folders found earlier are checked again after the update.
- A failed file from a paired instance says in plain words what went wrong, with the raw message under Details.
- A file from a paired instance that failed is tried again: after a broken transfer with a growing wait, after a refused import when the file or this version changes, or with "Try again" in the queue.
- A paired instance no longer shows as "Key refused" (and offline) because it was asked for something it does not share.
- Cold storage for paired instances: keep only what is being watched, is new or you pin on this one; a file leaves only after the other side's copy is verified, through the recycle bin, with a preview before it is switched on. A title the other side keeps is shown as "On <name>", not as missing or wanted.
- Paired instances can sync users (name, role, library access, password), switched on on both sides, over HTTPS or a private network only; a higher role waits for an administrator.
- A paired instance can work for the other one as a worker node: one switch on its row, off by default, approved once under Nodes.
- Metadata between paired instances is much faster: what the other side has looked up is taken over in pages instead of being asked one title at a time (where its key is an administrator's), pictures it already keeps are taken from it, and a single question waits for it less than a second.
- Per linked library between instances: "Send new files to it" has the other side fetch new files at once (where it allows it with "Fetch what it sends"), and "My removals do not reach it" keeps what you remove here to yourself.
- Paired instances keep their own versions: a file from the other side only fills what is missing and never replaces one owned here. Each linked library lists which titles have files here, there or on both.
- Click a node's or paired instance's name to rename it; a name given to a pairing here wins over the one it reports. This instance's name is a field in Settings > General.
- Nodes and paired instances have one on/off switch per row (off: no new work, running work finishes), and their settings have help tips.
- rDownloader as a download client, one entry for Usenet and torrents; the setup assistant finds it.
- Comicarr connects for comics and manga: import (with its wanted and skipped issues), sync and sending monitoring (pause, resume, wanted and skipped issues) back.
- Chaptarr connects like Readarr: import, sync and sending monitoring back, with ebooks and audiobooks kept apart; a book added here reaches it in the right format.
- New dashboard widgets to add from Customize: clock, month calendar, Solarr's own and each node's processor, memory and disk use, recent history, missing subtitles, cache and "on this day".
- A file path on a review, maintenance or transcoding page links to the item the file belongs to.
- A picture that is not kept yet no longer holds the page: it appears when it has arrived. Artist pictures, organisation logos and Discover pictures are fetched completely too.
- What an imported item is monitored for can be chosen for each found file, with the choices its library type offers.
- The side panel's "Open page" is now the large button at its top.
- Metadata of everything in your libraries is fetched in one go: a refresh with more works due carries on instead of waiting for the next run.
- Pictures: the cache now has no fixed size by default (the free disk share bounds it; a size you set still wins), a library's pictures are fetched in one pass instead of over days, browsers keep them for a month, and Cache settings show how many are kept and missing.
- The "wrong library" check is many times faster, its list is kept across restarts and shown at once with its time, and it runs again after scans (upgrade adds library database 0150).
- Import has its own entry under Tasks with Automatic and Manual sections and a dashboard widget showing what waits.
- Import shows what was found as a table (file, item, library, quality, language, why it waits), and you can correct many rows at once before importing: library, quality, monitoring, identity.
- **Files of items you do not have yet are imported.** A watched folder adds the film, series, album, book or comic a file belongs to, unmonitored, and imports it. **Add unknown items** (on by default) switches that off; then the file waits in Review with the suggested library. Items already in your libraries are unaffected.
- **Downloads Solarr did not send.** A download client can be set to import what finishes in its category anyway: copied or linked, never removed, and never from a category a connected *Arr uses. Off by default.
- **Import folders choose more.** Each watched folder takes one library or **Best match**, its own answer to adding unknown items, and what an added item is monitored for.
- **Upgrading** updates the settings database (0082); an older version cannot open it afterwards.

## 2026.12.4.2272 — 2026-12-28

- **The web interface has been redesigned.** A new default look, **Solarr** in blue, dark and light. The Jellyfin, Arr and Paper colour schemes are gone: a browser that had one of them shows Solarr; Lidarr, Sonarr, Radarr and Nord stay.
- **Upgrading** from 2026.12.3.2268 happens by itself at the first start: one small update of the settings database (0081), the others are unchanged. An older version cannot open the updated database, so keep a copy of `/config` if you may want to go back.
- **Things moved.** Activity is now Downloads and History; Storage is Files, Review and Storage; Manage is split between Review, Files and Transcoding; Scheduler, Logs and Backups are under Status; Nodes has its own entry; Import lists, Rules and the transcoding settings are under Settings, and quality profiles are Settings > Quality. Web UI settings are Settings > Appearance. Old bookmarks open the new place.
- **Conversions have separate queues.** CPU video, GPU video, audio and books each have their own limit, here and on every node, so a busy processor no longer holds up the graphics hardware. If you typed limits yourself, more can run at once than before: each number now counts only its own queue.
- **Nodes know their hardware.** A node reports its processor cores and how many conversions its GPU handles at once, and its limits follow from that until you type a number. A node with Converting on whose limits you never set now starts converting.
- **Nodes have readable names.** This instance is "Main", others "Worker 1", "Worker 2" or their host name; a pencil in the list renames any of them, and a coloured badge says whether it is online, paused or offline.
- On a phone the libraries, tags and disk settings show full names, and the dashboard fills each row with the widgets you may see.
- A long menu, such as Filter, now scrolls instead of running off the bottom of the screen.
- A person's page keeps their other names to one line, has one row of buttons with the rare ones under More, and a collection page has the same head as a title page. Section headings no longer say a library's name twice.
- Discover keeps the large search box on Suggestions, shows each list as its own row until you filter, and Hidden says when there is nothing.
- Episode and track rows are one line; Interactive search, Transcode and Stop wanting sit in the row's More menu, which says why Transcode cannot run.
- A title with a file on disk leads with Play (or Read), and on a phone the poster sits beside the title.
- **New menu.** The sidebar holds your libraries and the daily work: Downloads, Wanted, Review (everything that waits for a decision), Transcoding, Files and History, with the system pages below. Each page has one row of tabs, Settings has its own menu with a search over every setting, and old bookmarks still open the right page.
- **Library pages** have chips for All, Monitored, Missing, Upgrade wanted and Unmonitored, the other filters in the Filter menu, and a detail panel beside the grid: click a title to see it with Search, Edit and Monitor, move with the arrow keys, press Enter to open its page. The panel can be switched off, and Ctrl-click still opens the page.
- **One Collections, one people page and one studio or label page per library**, covering all its parts together; chips narrow Collections to one part or show the crossovers.
- **Library tabs:** the job list now sits under Insights, and Library settings has its own menu, with the library's folders in it.
- **One search for new titles.** The box at the top (large on the dashboard and Discover) asks every kind of library at once, shows each answer as it arrives and adds or requests a title from the list; it also searches your libraries, `/` focuses it, Ctrl+K lists new titles too, and "Add new" on a library page narrows it to that library.
- **A dashboard you arrange yourself.** Widgets for your libraries, wanted items, free space, downloads, transcoding, what needs attention, recent additions, duplicates, nodes, storage and more can be moved, resized, hidden and added with Customize; the setup checklist is one compact card. An arrangement of the old dashboard keeps what you hid and your order.
- On a phone, list cards have a selection box, so bulk actions work there as on a desktop.
- Statistics and the dashboard draw one growth line per library, its parts added up.
- Wanted has tabs for All, Missing, Upgrades, Subtitles and Incomplete, filtered by library. Subtitles lists the videos of every library that lack a wanted subtitle.
- Review opens on All: each kind of decision with its count, its first five entries and their direct action.
- The duplicate figure on tabs, the sidebar and the dashboard follows each duplicate list you open, instead of waiting for the next library check.
- Connections opens on All: a card for every download client, indexer, app and server with its state and a Test button. Status shows what needs fixing with a link for each line, and Storage, Nodes, Status and Statistics use the whole width.
- Settings and connection pages use the whole width, with the groups side by side. Appearance gathers light or dark, the colour scheme, motion, the detail panel and which libraries the sidebar keeps, in your order.
- Libraries is a table: what each holds, its folders, a switch to keep it in the sidebar, a button to its settings, dragging to order them, and an Add library button that opens the form.
- A title's page opens with its artwork, poster, facts and actions, the less used ones under More, and on a wide screen keeps details, people, collections and links in a column beside the content.
- Person, studio, collection and provider title pages share that head and use the whole width.
- Fixed: the Storage page and the free space on the dashboard stayed empty for many seconds while a network share answered slowly.
- Fixed: free space counted the same ZFS pool or server once per shared folder, which added up to many times the real space. The figures are right after the next storage check, which runs by itself.
- Fixed: with folder watching on, files in the recycle bin came back as library files: the originals a conversion or an upgrade replaced showed up as duplicates, and some were matched to another title. The next full scan takes them out again.
- Fixed: searching for a new series from the search box could leave out the very show you typed and list only specials and spin-offs.
- Fixed: a crossover said all its parts were held when only one was on disk; it now counts parts with a file.
- Fixed: pages no longer stand on "Loading" while provider pictures are slow to arrive; a picture still on its way appears a little later.
- Fixed: the albums wall of a music library, grouped by artist, redrew itself without end and kept a processor core busy.
- Fixed: on a phone the cards of a list (unidentified files, history, jobs, conversions) lay over one another when they held more lines than a table row.
- Fixed: on a phone the buttons of an episode or track row were cut off.
- Fixed: a newly added root folder did not record which disk it is on, so folders sharing a disk were not recognised as such.

## 2026.12.3.2268 — 2026-12-27

- **Upgrading** from 2026.12.2.1926 happens by itself at the first start: one update each for the library (0149) and settings (0080) databases, the others are unchanged. A library of several gigabytes takes some seconds to a minute. An older version cannot open the updated databases, so keep a copy of `/config` if you may want to go back.
- Transcoding encodes three short samples of a video first: it starts at the quality step that fits and skips files that would hardly shrink, instead of finding out after a full encode.
- Transcoding: each library can have its own list of sound and subtitle languages to keep, separate from the languages it searches for.
- Transcoding has a **Presentation** target for recorded talks and lessons (up to 10 fps, a keyframe a minute, mono speech), and a setting for the time between keyframes.
- Transcoding can encode in 10 bit and cut off black bars (both off by default), and the encoder tune of a target (animation, grain) now takes effect.
- Music and audiobooks are checked for damage before they are converted; a damaged file is reported and left alone.
- Fixed: transcoding to 1080p left 1440p and ultrawide videos at their size and enlarged some portrait videos.
- Fixed: transcoding to an H.265 target without a CRF of its own used the highest quality there is, giving huge files.
- Fixed: transcoding could keep a commentary, audio description or karaoke track as the sound of a language, and refused long files for a difference of just over a second.
- Where providers disagree about a title, the provider order of its library now decides (after a value you set), no longer the newest answer: a higher provider keeps its say when a lower one answered later. Existing titles are re-read once after the update.
- Linked libraries of paired instances stay in step: titles, their details, your tags, followed artists and which episodes and tracks are monitored are taken over, and a title you removed here stays removed. Optionally a pair also takes over removals (files to the recycle bin); a large wave of removals waits for your decision.
- A missing item a paired instance already has is taken from there, over the network or through a shared folder, without any download client or indexer, also when you press Search or add it.
- The Instances page lists for each linked library which titles are skipped and why, with "Add again" for those you removed.
- Migrate from another instance in one step: libraries with their titles and files, and optionally their settings, users and access, indexers, download clients and provider keys, with progress shown. A speed limit per instance, a sync button and what each pass did are on the Instances page. Files on their way from a paired instance show in Activity > Queue with their progress, and History names the instance.
- What you watched can be shared between paired instances, per user.
- A linked pair can leave searching to one side; an instance without a download client waits for the other and says so.
- Paired instances do not download the same thing twice: an item another instance is downloading is not searched here, and its page says so.
- Paired instances share what they computed of the same files: video phashes, preview pictures and audio fingerprints are taken over instead of read again.
- Solarr instances can be paired (Connections > Instances, advanced settings): request, approve and switch off per instance what is shared; one side behind a router is enough. An instance can be read-only for the others (Settings > General). Paired instances behind the same public address split each metadata provider's pace between them. Their folders are found on this machine where they are the same ones, and libraries can be linked, with suggestions. A paired instance's cached provider answers are used before asking the provider again.
- Worker nodes: the same image started with `SOLARR_MODE=node` on another machine (the NAS holding the files, a GPU server, a laptop) registers with your instance, finds the library folders by itself and takes over the work you allow: scanning, probing, pictures, fingerprints, converting, moving files. A machine without the folder can be sent the files.
- Settings > Nodes lists the machines that take work from this instance, with their priority, the kinds of work each may do, how much at once and where each library folder is on them.
- Settings > General has a name for this instance, shown to worker nodes and other Solarr instances.
- API keys can be deactivated and reactivated, renamed and given another end date, and limited to one purpose (worker node or another instance); an administrator can do all of it for any account.
- Fixed: a new album that arrived while the music details were just being read could stay without its track list until the next hourly run.
- Fixed: an album or episode noticed by the folder watch (or a shared folder) waited up to an hour for its details and file facts; they now follow at once, as after a full scan.
- Fixed: a folder moved into a library on the same disk was only found by a full scan, because it keeps its old date. The quick scan now reads it with everything below it.
- Fixed: a SABnzbd, NZBGet or Soulseek client added in the web interface kept finished downloads in its list although Remove completed was on. Clients added before are covered too.
- Fixed: with tags written on import, the files of a finished SABnzbd download stayed in the download folder, because the tagged library file no longer matched them.
- A wrong provider id on a person can be forgotten (Provider ids on their page): it is not linked to them again by a refresh or a merge, and can be taken back.
- Merging two people can be undone, also when Solarr made the merge itself: the person kept lists who was merged in, the undo shows what goes back first, and an undone merge is not made again automatically.
- Music libraries have a **Names** setting: English or Latin-script names of artists, albums and tracks, where MusicBrainz has them, in tags, new file names, the rename preview and the album page.
- **Classical tagging**: albums with a classical genre get composer, the composer's sort name, conductor, lyricist, work and movement written into empty tags, and their page groups movements under the work. Settings per library: by genre (default), every album, or off.
- **Use a file I have** on a missing track: pick a file on the server or one your library holds, see it beside the track and where it would go, and copy it into the album. The original stays.
- **Match tracks** on a held music folder: its files beside the album's tracklist, re-paired by dragging or per file, optionally recognised by audio; only the paired files are placed; the rest, and files no better than the library's own, stay held until you place or dismiss them.
- System > Backups can restore a whole backup: upload it, see what it holds and whether passwords stay readable, and it is swapped in at the next start with the replaced databases kept, which the page then says. A backup made by a build whose databases differ is refused before anything changes. A backup can also be downloaded without the encryption key.
- The web interface works under a reverse proxy's sub-path (`base_url`); before, it asked for its files and data at the root.
- A download too large for the download drive is no longer sent by the hunt, RSS or Search all, not only one too large for the library.
- The recycle bin shows which job or user put each entry there.
- Various Artists can no longer be followed by adding it as an artist or by a Lidarr import.
- With the Navidrome tag profile each track gets the date it first came out (`originaldate`).
- Database maintenance compacts the search index.
- Connections > Rules sends one event to one webhook when it matches a library, media type, tag, reason or the quality profile the release or file fits, with a dry run against recent events and a history of what each rule did or why it did nothing. A rule whose library or tag is gone is marked as never matching. A webhook may now subscribe to no event and be used by rules alone.
- An artist's page files releases into live, compilation, soundtrack, remix and spoken-word sections too, with a completion bar per section (releases added earlier move there once their details are read again).
- **Fix a wrong match** on an album's page: search or paste a MusicBrainz link or id, and that album's files (no others) become the one you name; nothing moves on disk. A pasted MusicBrainz link or id works in every album search, and here also a Deezer album link, for a release MusicBrainz lacks.
- Search results in **Identify as** keep their height, so the button never moves under the pointer.
- Library rules can ask for a word in the title or artist name, and for items no metadata source knows. A Best match import now places a new music album by these rules (a classical album goes to your Classical library); **Files → Belongs elsewhere** lists what you already have that they claim, to move with a preview.
- The album list can be filtered by an open finding (no cover, empty tags, damaged audio and so on).
- A video under 30 MB is no longer ignored outright: it is imported when its running time fits the known length of the film or episode. A small clip beside the full-size video is left alone.
- Findings now also report albums without a cover or with missing details, empty tags (filled with one click, undoable), and tags that disagree across an album or name another one. A missing cover or missing details is asked for again (a bulk fix asks an album once in 30 days) and stays listed until it is there.
- An album can be retagged to another release (deluxe to standard, a remaster): every change is previewed per file, tracks are never matched by number alone, and it can be undone. Only the files' tags change.
- Music files that lack an album, artist, title, track or disc number, date or genre get them written (Settings > Libraries > Naming and tags > Fill empty tags, on by default). A value your files already have is kept, and so is one you changed or removed afterwards.
- Manage > Files > Tag changes lists every value written into your files, before and after, and puts them back per run or per file. A file replaced by another one is left alone. In safe mode no tag is written, put back or retagged, and a click says so.
- The "Finish setting up" card also covers a media server, a notification, a first backup and your *Arr apps, and each step can be hidden on its own.
- A library's File management page offers recommended defaults: every switch it would set is listed, and only the ticked ones are saved.
- Folders taken over from an *Arr can start read only (on by default while running beside it); each has its own switch under Storage.
- Adding a library folder now says what is doubtful about it: inside or around another root folder, overlapping a download folder, or on no mapped volume of the container. A Windows path is refused with what to do.
- Settings > Metadata shows each provider's requests of the last 24 hours, and a **Resume** button asks a failing one again at once.
- Logs has a **Diagnostics** tab: a bundle for bug reports (version, settings, health, databases, tasks, log) with keys, passwords, tokens and public IP addresses struck out (host names of your services and names of your media and libraries stay in), shown line by line before you download it. Nothing is uploaded.
- Logs has a **Problems** tab: warnings and errors grouped by kind with how often and when, the lines of the job or request behind one, and "Mark reviewed" until it happens again. Faults of the web interface show up there too.
- Music libraries check their audio files: every file is decoded once, when nothing else uses its disk, to find damaged, cut-short and mostly silent files, lossless files made from lossy ones and FLAC checksum mismatches (Settings > Libraries > Quality > Audio checks, on by default). After updating, this reads the whole existing music library once, one file at a time.
- A lossless file made from an MP3 of about 128 kbps is ranked as that: it never meets a lossless target, and a real MP3 320 beats it.
- A download that is cut short, mostly silence or a damaged lossless file waits in review, its release is not taken again and another is searched for (at once the first time, later after a growing wait); each of the three holds can be switched off per library.
- Manage > Files > Findings lists these problems with what was measured. "Fix all safe" replaces damaged and cut-short files (every copy measured again first; to the recycle bin, kept as long as your recycle bin setting says; blocked and wanted again); other findings, such as a file much shorter than listed, are fixed only when you choose them; findings can be dismissed and a fix undone. Keys: j/k to move, f to fix, d to dismiss.
- A music library can prefer **explicit** or **clean** releases; new naming tokens `{Explicit}` and `{Artist Disambiguation}` keep editions and same-named artists apart.
- **Soulseek**: downloads wait while slskd is signed out, and are asked for again from the same peer afterwards; faster
  peers are preferred between equal releases.
- **Clean up unclaimed downloads** (off by default, Connections → Download clients): what no client lists any more in
  Solarr's own SABnzbd and qBittorrent categories goes to the recycle bin, after a preview.
- Folders whose album tags say little are identified by the ISRC codes (and Spotify links, with your Spotify credential) their files carry.
- A music download that turns out to be another album is imported as that album only when your library does not already hold it complete; otherwise it is removed. Either way the release is blocklisted and the wanted album is searched again (after a second such download only later); History says what it turned out to be.
- The same check covers films, when the downloaded file names another film by title and year. A scrambled name, a pack with the wanted film in it or an nfo naming the wanted film is imported as before.
- **Also add older albums** on an artist follow now does what it says: off, only releases from about a month before the follow on are added; on, the whole discography. Follows you already have, and those a Lidarr import makes, keep bringing the whole discography.
- Following an artist also brings releases MusicBrainz does not list, from Deezer, marked **Deezer only** (on lists, Wanted and artist pages; the custom filter **Not in MusicBrainz** finds them). A follow you already have takes only ones released from now on, until you choose **Also take the back catalogue** on it (the number is shown first); a release MusicBrainz adds later is joined to the one you have. Each follow can leave them out (**Releases MusicBrainz lacks**).
- Following an artist has a **Release status** choice: official releases only by default (every status in a library that lists bootleg-only releases), with promotion, bootleg and pseudo-release to tick.
- Searching for music to add lists tributes, karaoke and re-recordings below the originals, unless you search for them.
- Names in other writing systems no longer count against a match: a Japanese, Chinese or Russian spelling beside a Latin one is treated as unknown, artist aliases are used when judging releases, and fullwidth, Traditional Chinese and kana spellings are recognised.
- Matching tells recordings apart better: an instrumental, karaoke, remix or other mix is no longer taken for the song (nor a tribute or karaoke act for the artist, or "Vol. 3" for "Vol. 2"), while remasters, dash-written versions ("Song - Live") and live albums are still recognised.
- A release whose torrent or NZB file list holds a program, or only lossy music although it is named lossless, is not sent to the download client; it is blocked and the next one is tried. To take it anyway, remove it from the blocklist and grab it again.
- Wanted says why each album is still missing (nothing found, every release refused and by which rule, search failed, not released, wrong content, broken audio, releases that held programs or lossy files under a lossless name, download failed, ...) with counts to filter by, and a work's History tab has a Timeline of its searches, refused releases, downloads and import checks.
- A folder that loses most of more than 100 files in a full scan, such as a mount inside a root folder that went away, is held for you to accept instead of being marked missing.
- Backups are checked: a copy of a damaged database is kept apart as `.damaged` and reported under health, and the newest sound backup is never rotated out.
- A damaged library database that no backup can replace is rebuilt at start from what can still be read, keeping the damaged files in `db/recovery/`; `solarr salvage` does the same by hand.
- AcoustID has a second key field, the user key of your account: AcoustID refuses lookups without it from 1 January 2027.
- Last.fm, Discogs, Spotify, ComicVine, Metron, MyAnimeList and AniDB keys can be entered under Settings > Metadata. A Last.fm key refused for lack of Last.fm Pro shows as such, and Discover keeps the other sources.
- Tags are written to a copy that replaces the file only when its audio is unchanged (Settings > Libraries > Naming and tags, on by default). Without block cloning this writes each tagged file once more.
- Fixed: tags could not be written into AIFF files at all.
- Fixed: an episode whose file is gone from the library could not be imported again; the import took the missing file for a copy it still holds.
- A skipped import says why in its row, and a video below 30 MB is reported as taken for a sample instead of "no library holds what this is".
- Fixed: the import page's recent paths and the hidden columns of the artist and album lists were not remembered.
- The naming page speaks of files instead of tracks in film, book and comic libraries, and its examples show the audio and subtitle language tokens.
- Fixed: the import preview of a Lidarr with a very large library failed with "response exceeded the size limit", or when Lidarr took over a minute to answer.
- Switching a series to another numbering offers the renaming of its files in the same dialog.
- Music videos are upgraded properly: judged by their picture instead of the album's audio cutoff, a worse one is refused, and a better one of the same name no longer fails with "destination already exists". A release of a longer title ("Long Way Home" for "Home") is no longer taken for the video.
- The full sidebar shows from a width of 1024 pixels (was 1100), and lists become cards below 768 pixels (was 700).
- The Edit library dialog also offers what a scan monitors and the maximum rating of every media type that has them, in that type's own words.
- Fixed: changing a library through the API without naming `monitor_discovered` switched it back to monitored.
- Importing from Lidarr, Radarr or Sonarr can take the filters you saved in their lists: the preview names each one, and the rules that have no counterpart here. They are saved as your own filters in the library's list.
- Fixed: the original language of a series or movie is stored in one spelling whichever provider named it, so filtering by language finds them all; older entries change at their next metadata refresh.
- Sending a release whose numbers fit two episodes (aired and DVD order, for instance) asks which one it is, and the download is imported there.
- Fixed: a proper or repack of a film, episode, book or comic you already had was downloaded and then refused by the import as no better.
- A library with several root folders can choose where new items go: most free space, largest free share, in your order, evenly in turn, or by shares (Settings > Libraries > Folders).
- A single file lying directly in a watched download folder is imported on its own, with the subtitles named after it, and so is a download that is one file without a folder; both failed before with "the source is a file, not a folder".
- File names of movies and episodes can hold the audio and subtitle languages (`{MediaInfo AudioLanguages}`, `{MediaInfo SubtitleLanguages}`, written `[EN+DE]` as in Sonarr and Radarr); a codec or resolution the release name does not state is taken from the file, at an import as at a rename.
- More results: RSS finds a wanted album however the release spells its artist (accents, "The", punctuation, a guest), and also albums that are only below their cutoff and wanted music videos.
- Fixed: music whose lookup failed because MusicBrainz was out of reach is tried again instead of counting as unknown; a year in a file name is no longer read as a track number.
- Fixed: a newly imported album no longer shows up at once as a rename; albums of artists Lidarr does not monitor are imported unmonitored.
- Fixed: an album cover that cannot be read no longer rewrites the album's files on every run, and embedding covers needs far less free space.
- Fixed: an artist portrait that could not be fetched during an outage is fetched later, and one folder that cannot be written no longer ends the lyrics run.
- Fixed: the naming tokens for a movie's original title, certification and collection were always empty.
- Fixed: a movie only Radarr's service knows is found when TMDB has no hit, and can be added from the review; one film no source knows no longer keeps a collection from being followed.
- Fixed: performers and studios of adult suggestions were not recognised as yours, a larger search showed ten hits only, a performer was not read for three months after an outage, and a studio could be stored under another server's id.
- Fixed: Discover's upcoming audiobooks ended at the first one without a date.
- Fixed: Hindi subtitles ("Film.hi.srt") were taken for subtitles for the hearing impaired of no language, and picture subtitles (.sup) stayed behind when their video was replaced.
- Fixed: a book titled by a year is found, translators and illustrators are no longer counted as a book's authors, and book and comic metadata in older character sets is read.
- Fixed: writing ComicInfo.xml keeps the archive's own comment and never cuts an oversized file; reading lists match a series spelled with other apostrophes, accents or "&".
- Fixed: scene releases keep their release group and last word, live recordings named by a date keep what follows it, and a stopped server no longer sends albums it was looking at to review.
- Changed: a quality profile's scoring condition on a field that does not exist is refused when saved instead of never matching.
- Fixed: one library or folder a media server refuses no longer keeps its other libraries from being refreshed, and an error of Stash is shown instead of counted as success.
- Fixed: subtitles from OpenSubtitles stopped about a day after a start until the next restart; episodes of a series' later years are found again.
- Fixed: books are now really found on Wikidata by their ISBN, and one unknown id no longer hides the descriptions, pictures and links of up to fifty others for a week.
- Fixed: a spent quota at Deezer or Last.fm, or a ban by AniDB, is no longer taken for "unknown title"; after a ban AniDB is left alone for a while.
- More results: Open Library works that were merged into another, Discogs artists that share a name, all covers of a long manga, and podcast feeds in older character sets are read.
- Fewer requests: what a provider does not know is remembered for twelve hours, and a MusicBrainz id that was merged into another for as long as any other.
- Fixed: a library that had ever been given a folder by its own placement rules could not be deleted.
- Fixed: exporting and importing the settings lost what a library keeps per media type (its defaults, its own provider order, music videos, bootleg-only releases), and refused two media types of one library sharing a folder.
- Security: a new media type of a library no longer opens to accounts that may not see the library; a proxy password in an imported document is stored encrypted.
- Fixed: a free-space reserve given in percent was ignored for downloads; the pace set for a local provider was ignored; the default provider order of manga could not be saved; changes of connections, indexers and webhooks now also trigger the daily settings backup.
- Fixed: a webhook whose receiver answered 410 was never switched off, and one dead receiver held up the others' events. The error shown no longer contains the receiver's address, which can hold a token.
- Fixed: a media server that was off for more than ten minutes never heard of what changed meanwhile; it is now told for about eight hours.
- Fixed: Load more on Discover could skip titles of a page that was only partly read, and automatic adding could add a kind the library has switched off.
- Fixed: a subtitle provider whose downloads are used up ended the whole search; the next best subtitle of another provider is taken.
- Fixed: one media server user whose watch state cannot be read no longer keeps the others from being read; several import list filters and lists without their own ids now work.
- Fixed: a conversion that failed after its original went to the recycle bin left the library without the file; it is now finished by itself, also when the disk was away, and a file that cannot be checked is never taken for gone.
- Fixed: a "Transcode now" cut short by a restart stayed "running" for good while transcoding was switched off.
- Fixed: conversions to MKV with MP4 text subtitles, to MP4 with TrueHD sound, to WebM, and with a quality target that names no video codec always failed.
- Fixed: "Select all matching" under a status, level or letter filter changed, edited or moved more works than the list showed, up to the whole library; bulk actions now follow every filter of the list, and one that names no selection is refused.
- Security: works of libraries, or with tags, that a user may not see no longer appear to them in the calendar feed, the queue, missing subtitles, statistics, wanted parts, similar videos, scans and moves. The blocklist is for administrators. A request whose body stalls is ended after a minute.
- Fixed: an indexer's figures could fall on another indexer; saving an indexer could lose settings when it could not be read first; a removed connection, title or conversion answered with an error instead of "not found"; long lists could not be saved; an unknown folder whose name contains two dots could not be handled.
- Security: a redirect to another host, or from https to http, no longer carries any service's API key; nested XML from an indexer and RAR files asking for gigabytes of memory are refused; a link inside a library that points outside it is refused even when its target does not exist yet; a masked password shows less of itself.
- Fixed: a slow disk could mark a good video as damaged at its end; a file whose name is near the length limit could not be written; repacking a comic could drop a page when two pages differed only in their format; the public address check waited six hours after one failure.
- Fixed: a subtitle file or an audio or subtitle track in Ukrainian, Hebrew, Arabic, Romanian, Turkish, Czech, Hungarian, Greek and a dozen more languages was not recognised as that language, so a language profile judged the file wrong and its subtitles were fetched again. Files read before are read once more in the background.
- Fixed: torrent files from the built-in torrent sites (those of the indexer list beyond Prowlarr's native ones) arrived damaged and no client could read them; only magnet links worked.
- Fixed: every built-in torrent site that takes an API key (about 150 of them) failed to sign in with "the sign-in form was not on the page". Sites that want a thank-you before a download, and those whose link is found by a request first, now work too.
- Fixed: a built-in torrent site is signed in to before its first search, and again when its session ended; before, it could go on answering nothing. A site that was only down is no longer treated as having refused the sign-in for 15 minutes.
- More results: Redacted, Orpheus and the other private and public trackers with their own API give everything they answered, not only the first hundred; a Soulseek search that peers keep answering is read in time instead of being lost; one failing page of a site no longer drops the others' releases; the Internet Archive is asked for the right kind of item, and titles with ":" or brackets no longer break its search.
- Fixed: of a release listed by two indexers the preferred one was kept even when it had no seeders, needed a password or was waiting for its protocol, so the release was not grabbed although the other could.
- Fixed: an RSS sync cut short, or whose further pages failed, could skip the releases it had not got to for good.
- Fixed: one bad character in a title, or an answer in an older character set, made a whole indexer answer unreadable; an indexer's error is now shown in its own words.
- An album is upgraded by score as films and series are: a music release of equal quality that your release rules score higher, or that is a proper or repack, replaces files whose own release is known. The Why of a replaced or refused file now always names the file that was kept.
- Fewer requests: an indexer without pages is no longer asked the same question up to three times.
- Security: download links of music releases, and of trackers and sites that sign in with a user name, passkey or settings, no longer keep the credential in the database.
- Fixed: a torrent that was already in the download client could be deleted with its files when Solarr failed to record the download; a torrent of your own in Transmission, Deluge, rTorrent, µTorrent or Flood is no longer taken for Solarr's (and removed after the import).
- Fixed: with more than ten finished SABnzbd downloads waiting at once, the rest could be taken for removed.
- Fixed: a download the client could not remove at that moment stayed there for good; the removal is now repeated until it works.
- Fixed: a seeding time goal was never reached with rTorrent, µTorrent, Flood and aria2, which do not report the time; Solarr counts it from the import. aria2 now also reports its ratio, and a full disk there no longer blocklists the release.
- Fixed: a download client that does not answer no longer counts as refusing the release, so not every other release is tried on it in turn; a damaged torrent or a magnet link that names nothing no longer ends the search, the next release is taken.
- Security: a crafted torrent file could end the Solarr process; folders a download client reports are never created or moved outside the download folders.
- Fixed: a disk that was away while files were read could mark its files as unreadable, or as music without a fingerprint, for good.
- Fixed: one folder Solarr may not read (such as lost+found) no longer stops the scan of the whole library; it is skipped and named in the log.
- Fixed: files of a folder that was deleted or renamed outside Solarr are marked missing within seconds where folders are watched, not at the next full scan.
- Fixed: "Generate previews" pressed while files were already being read did nothing.
- Artists, authors, labels and other people and organisations can be tagged; their items have those tags in effect. The Lidarr import carries artist tags over.
- The page of an item shows an administrator which of its tags decide something (release rules, quality profile, indexers, webhooks), from whom it has them, and which are overruled.
- A webhook can be limited to tags (Settings, Tags, open the tag): it then hears only of items carrying one of them, and of events that concern no single item.
- A tag can choose the quality profile of the items carrying it, per media type (Settings, Tags, open the tag); an item's own profile still wins.
- An indexer can be limited to tags (Settings, Tags, open the tag): it then serves only items carrying one of them.
- Release filters can be put on a tag (Settings, Tags, open the tag): they apply to every item carrying it or a tag below it, or whose artist, author or label does, unless the item has its own rules.
- Sorting a large library by status, quality profile, genre or tag is instant (about 2-3 ms a page at 250,000 albums, was 220-440 ms). The upgrade fills the stored sort keys once (a few seconds for a library that size).
- Navidrome profile: composer, lyricist, producer, engineer, mixer and the other credits, with their MusicBrainz ids, are fetched in the background (task "Fetch recording credits") and filled into the files' tags.
- Tag writing: files of an album with no MusicBrainz release now get artist and album artist where empty (with metadata writing or the Navidrome profile on); the Navidrome profile also fills an empty album artist.
- The Lidarr import carries release profiles and custom formats over to the artists (by tag and quality profile), and both it and the Sonarr import list in the preview which rules cannot be carried over, and why. A format scored so low that a profile would always refuse it becomes a must-not rule.
- Release filters (must contain, must not contain, preferred words, release groups) can be set on an artist, author or label: they apply to every work of theirs, later ones too, unless the work has its own. Music albums can carry their own as well.
- The activity history is now cleaned daily: entries older than a year are removed (Settings -> General, 7 to 3650 days). A password stored with older hashing settings is renewed at the next sign-in.
- Scheduler: "At startup" is one schedule of a task like the others, so a task can also run at startup only. In the API it is the cadence "startup"; the separate run_at_startup field is gone.
- A download that is only worse than the file you have is no longer left waiting in Review: it is skipped, blocklisted, tidied away and the next release is searched for.
- Review of a queued file: Move to library carries it, with its subtitles and other side files, into a library its folder does not belong to (preview first). It waits there for you to place it. One file at a time.
- After an import, cover art, cue sheets, logs, subtitles and other non-media files left in the download folder go to the recycle bin too; only media that was not imported (or an unknown file) keeps the folder, and the download names it.
- A finished SABnzbd or NZBGet download that Solarr turns away (already owned, worse, below the profile or blocked content) now goes to the recycle bin with Remove completed on. A refused torrent with a seeding goal stays in the client until the goal is met.
- A quality profile's minimum score gain now applies to films, series, books and the other types too, not only music: a release equal in every tier replaces a file when it scores at least that much more and the file's release is known.
- A scanned file whose name still states its source and release group counts like a grabbed one in upgrades (including PROPER and REPACK); files already in the library are read at their next scan.


- A series can also be numbered by a TMDB episode group or a TVmaze alternate list (DVD release and others), from its Numbering dialog: the preview shows what moves, what could not be matched and what to check, and switching back is possible.
- Series whose DVD (or another) order differs from the aired order: a release or file numbered by either order is now read by both. The episode title, air date, absolute number or a file's length decides between them; when nothing does, the release is not grabbed on its own (you can still send it from the search) and a file waits in Review with both episodes to pick from. Season packs are still grabbed by the series' own order, each file then read at import. Refresh a series once so its other orderings are stored.
- Fixed: a background job for a film, series, book or other work that was removed meanwhile showed as failed; it now ends quietly.
- Fixed: a finished SABnzbd download stayed in the download folder for ever. With Remove completed on, what the library holds a copy of (and junk such as .nfo files and samples) now goes to the download folder's recycle bin; anything else stays, and the download says so.
- Clearer wording: a held item with suggestions says that none is sure enough or several fit equally, an import decided later says it waits for a library, and the metadata type pages write the type's own name.
- Fixed: on a narrow phone screen the menu button was pushed off the header; the search box now gives way instead.
- Review and import results name the year of every suggested film, series, album, book or comic, so works of one name can be told apart.
- Importing into a chosen library now also says what another media type reads in a folder that library knows nothing of (a series episode in a film library), so it can be sent there.
- Fixed: an import that stopped with an error no longer reports done on its retry with an item left unread: the item is inspected again, and if the last try fails it and the import say why.
- Fixed: an import of a file whose length does not fit (or that was refused for another reason) after its film, series or book had been added for it lost its result with a database error; the unit is now held in Review with what it read and, for a length, both lengths.
- Fixed: a metadata source that does not answer is asked again the next day instead of after the work's normal wait (up to three months); an audiobook added while its narrator source was down gets its narrators that way.
- Why a file replaced another (or was turned away) is now also shown from History (the Why button) and on a work's History tab.
- The search box (Ctrl+K) finds a setting by name or description, global or per library and on every view level, and takes you to its page (switching the view if the page needs it).
- A running bulk action (edit, monitor, remove) can be stopped between two items from the status bar or the selection bar; what is done stays and is counted.
- Status words in the queue, history, albums and import results, and the default library names, are now part of the translatable texts.
- The review page of an unidentified file lets you pick which of its folder's libraries places it, and offers the library of the type the file reads best as.
- An import unit that reads best as another media type can be sent to a library of that type and confirmed there; the refusal to commit it now says so. Music scans also list what an audiobook library would read in a file they hold.
- A library's duplicates report shows every group, not only the 300 with the most to free, and loads in pages. API change: `GET /categories/{id}/duplicates` takes `cursor` and `limit`, answers `total` and `next_cursor`, and no longer has `limited`.
- Large libraries: sorting the works list by size, quality profile, status, genre, tag or a facet is two to three times faster.
- The Indexers page shows how many searches each indexer was asked and how many releases it answered in the last 30 days.
- Fixed: an indexer whose capabilities list no music (or TV, film, book) search is now asked with a plain search instead of being sent a request it refuses.
- Fixed: sending a torrent again after an earlier download of it had failed, been removed or finished ended in an error.
- A finished download removed from the client while its files are still there now waits in the queue, naming the folder, instead of being marked failed.
- The Health page warns when a download client is paused while downloads are waiting in it.
- Series searches also ask indexers by TVRage id and TMDB id where the indexer supports them (a TVRage id is picked up at the series' next refresh).
- People across libraries: an actor whose TMDB page names no Wikidata item is now also recognised as a music artist when Wikidata's entry for the artist names that TMDB person.
- API change: queue, held releases and history name the work `work_title` instead of `album`.
- Metadata settings: each series metadata source has its own "Test this source" button, TheTVDB included. API change: `POST /metadata/tv/providers/test` is now `POST /metadata/tv/providers/{id}/test` and answers one result.
- A series page's Columns menu can hide quality, video codec, audio, subtitles, release group and size one by one.
- Series can be ordered by next airing, previous airing and rating, and films and books by rating; rating is also a custom filter.
- TV libraries: a "Default series type" setting (standard, anime or daily) for new series, beside what the library's kind decides (Quality page, "Identification").
- Collections, crossover events and the removed-works list load in pages and draw only what is on screen, so large libraries stay quick.
- API change: `/ignores`, `/works/exclusions`, `/franchises`, `/crossovers` and `/arr/imports/{id}` answer one page at a time (`cursor`, `limit`, `next_cursor`); `/works/exclusions` answers an object with `items` and `total` instead of a bare list.
- Fixed: with "remove completed downloads" on, a download was removed with its files although one of its items could not be placed or fitted no library; it now stays in the download client.
- Films a Radarr import adds that no metadata source knows are now marked "Unconfirmed" until a provider confirms them.
- Fixed: adding a work now suggests libraries whose kind rests on a genre outside the built-in genre list (the adult kinds, light novels, adult fiction, reference).
- A read-only root folder is left alone by two more things: no subtitle file is written beside its videos, and empty folders on it are no longer deleted after a scan.
- API change: the four per-provider key endpoints (/metadata/tmdb, tvdb, theaudiodb and acoustid /apikey) are gone; every provider key is stored with PUT /metadata/providers/{key}/apikey.
- Lidarr import: the preview now also counts the albums it would add per root folder, new and already here, as the chosen options would take them.
- Library settings: File Management is drawn from the same settings list as the other library pages, and its settings can be read and changed through the library settings API. API change: the library settings and media types answers carry catalogue keys instead of English names and help.
- Identification: a file or folder that says "The Movie", "The Series" or "The Animated Series" now finds the title that leaves it out, and the other way round.
- Identification: a match below the commit threshold is now placed when it is clearly ahead of every other candidate (at least 0.75, 0.15 ahead, and nothing contradicting it). The evidence shows both scores; each library can switch it off (Quality page, "Identification").
- Identification across media types: what a film, series, scene or book lookup each read in the same file is weighed together. An import goes to the kind clearly ahead; a scan never files something its library reads worse than another kind would, and Review shows both readings. A match placed only because it is clearly ahead is placed only after every other kind has been asked, for imports into a chosen library too.
- Music enrichment, credits, ratings, genres and franchise expansion that run while their work is removed now end quietly instead of failing and retrying.
- A refresh or enrich that is still running when its work is removed (for example by reverting an import) no longer stores the work again as an empty entry.
- Import: a unit that is one file in the source folder shows its file name instead of "(this folder)". The TV library setting "Monitor new seasons" is now stored the way it reads (on = monitor).
- A file that keeps its work no longer shows a "queued, waiting in Review" attempt after a rescan of an unchanged album.
- A held import unit a person picks is recorded as having created its work, so reverting the session removes it; a revert while a placement of the session still runs is refused. Adds from import and scan ask only the fast providers and queue the slow ones as an enrich job.
- A media module that panics or keeps failing (a job, a refresh, a search, hunt, scan, add or any other call into it; refused requests do not count) now shows on the Health page with the cause, and the entry goes away by itself after its next success.
- The quality profiles, cutoff and language profile of a library are held as library settings that name the profile they point at, so deleting a profile still refuses while a library uses it.
- A TV library's "monitor new seasons" and "episode title required" are now settings the TV module registers; an upgrade copies them and an export of an earlier build still sets them.
- The tag-writing switches and artist-alias merging of a library moved into the per-library settings store; an upgrade copies them.
- The file-management settings of a library (propers, rescan, file date, permissions, extra files, media server files and the rest) moved into the per-library settings store; an upgrade copies them and the YAML export is unchanged.
- The library scalars monitor-what-a-scan-finds, release types, TV monitor, search share, rating limit and allow-unrated moved into the per-library settings store (upgrade copies them; export lists them under `settings:`, old documents still import).
- The "Upgrades allowed" switch of a library moved into the per-library settings store with the delay profile (upgrade copies it; the YAML export writes it under `settings:`).
- A failed import no longer leaves an empty film, series, book, comic, scene or album behind: the work the import added is given back when nothing of its unit was placed (one that was held, has files or was asked for is kept). Music now adds its album before placing its files like every other type.
- Per-library settings now live in one store with a registry: `GET/PATCH /libraries/{id}/settings` lists each setting with its definition and value, and the library's Quality page draws its delay profile from it. The delay profile moved there from the library row (upgrade copies it); the YAML export writes it under `settings:` and still reads the old keys.
- Reverting an import now removes the film, series, book, comic or scene the import added, for every media type (before, only music did), and keeps one that was already held, that has files again, or that a person asked for since.
- A work known only by its folder or tags now has an "Identify as..." button on its page, for every media type: pick the real work and its folder is placed as it. A suggested candidate in Review shows the provider's poster or cover where one was given.
- A fansub batch folder such as "[Group] Show (01-12) [1080p]" is now read as a release name: its series is found and each absolutely numbered file lands on its season's episode instead of waiting in Review.
- A language profile's "Reject dubbed" and "Prefer original audio" now work: with the work's original language known, a release that names its audio languages and none of them the original is refused, and one carrying the original ranks higher; unknown languages refuse nothing. Search, RSS, interactive search, upgrades and the score preview (new `original_language` field) agree.

- "Change File Date" now also applies when a library is rescanned, for every media type: a file takes its episode's air date or its work's release day (a music file keeps its tag date), so files already in the library are dated, not only those imported afterwards.

- Wanted (episodes, issues and other parts) can be filtered by title and read oldest first as well as newest first.

- A held import preview now names what it found: each candidate shows its title, year and creator (as the provider answered, else as the folder reads), not just an id.

- A book, audiobook or comic series that no provider knows, but whose folder or file names give an author and title (or a series), now appears in the library as an unverified work: counted and browsable, never wanted or searched, its files still listed in Review, and released when a later scan or "Identify as" finds what it is.

- An import preview adds nothing to the library any more: a folder the names identify is held for you with the film, series, scene or book it looks like as a candidate, and the work is added only when you commit it or the import places it. Library scans add what they identify the same way for every media type.

- Searching for an episode of a series also asks for the series it shares a broadcast with, by that series' name and numbering, so manual and automatic searches find releases named after it just as RSS does.

- A series' name and overview now follow the metadata language from TheTVDB's translations (as episode titles already did); the name it had stays as an alias, and a series with no translation keeps the original.

- A release named after one series is now offered to another series' wanted episode when the two are linked as the same broadcast, read in that series' own season and episode numbers, even when the first series does not want it.

- A multi-disc album whose files carry no disc tag now keeps its discs: the disc is read from a `1-01` or `CD2` in the file name, the disc folder, or a `(Disc 2)` on the album tag, and that suffix no longer ends up in the album name or folder.

- Series and films store their original country (from TMDB and Skyhook) and the Series and Films lists can be filtered by it.

- Music library scans run on the scan steps every other media type shares; what a scan identifies is unchanged. A music scan now also takes out of Review a file that has since been placed on an album, as the other types' scans do, and a file identified later leaves any unverified work it was on, a music video's too.

- A file you identified by hand in a film, series, scene or book library is no longer identified again by the next library scan, as music already did.

- Following a person TMDB does not know now works through their Wikidata item (which also carries a MusicBrainz artist's); a person with neither says so instead of following nothing.

- Music imports place through the same steps as every other type: more files of an album already in the library go to the root folder its files are on; a root folder's minimum free percentage is now respected by every import, not only music; a chown group that does not exist is reported for every type; and an extra file such as a lyrics or subtitle file follows its track or video whatever the case of its name.

- Imports of every media type now decide in one shared step: a film, scene, book or comic whose files match blocked content is reported as blocked content (skipped) instead of as a failure, and a music video that no root folder can take waits for room instead of failing.

- A series page has a Columns menu that hides file and quality chips, runtime, air date or credits; the choice is in the address, so a link carries it.

- A Wanted page under Calendar lists what is wanted across every library you can see, with Recently added beside it, and filters by library. Episodes and other part-wanted types list together.

- Transcode, Files, Users and Statistics are tabs inside Settings (Storage and System) instead of sidebar entries of their own.

- A series page with provider fanart shows it as a header backdrop.

- The Sonarr import page says that tags, series type, release profiles and scored custom formats come along with each series.

- A refused rename or drain names the files it refused, not only the reason.

- The files of a series, film or book show the release group their name claims, as a chip beside the quality tags.

- Opening a library of several sections on its whole-library page no longer fails to remember that page.
- Subtitle searches now carry the work's IMDb and TMDb ids (a series' ids as the parent for an episode), and the manual search follows the library's hearing-impaired rule unless you override it in the dialog.
- Subtitles can be fetched: OpenSubtitles.com, Subdl and Subsource are searched, each candidate is scored (exact file hash, release group, source, resolution, title, year or episode) and the best is written beside the video as `Name.en.srt`. "Find subtitles" on a video's Files tab searches by hand and lets you block a subtitle; a nightly task and the end of each probe fetch what the library profiles want, within the providers' daily limits. Off in safe mode.
- Settings > Subtitles: choose per video library which subtitle languages are wanted (with forced and hearing-impaired preferences and a minimum score), store provider accounts encrypted, and see which videos still lack a wanted subtitle. Nothing is downloaded yet.
- A held import folder whose series matches by exact title and exact year (but sits under the confidence floor, for example because the edition is in another language) now offers a one-click Confirm.
- Subtitles: a subtitle Solarr downloaded is replaced when a strictly better-scoring one turns up (the nightly fetch looks again after filling what is missing); the old file goes to the recycle bin first. Your own subtitle files are never replaced, and a subtitle you picked by hand is never upgraded automatically.
- Libraries page: each video library card shows how many videos still lack each wanted subtitle language and links to the missing list in Settings > Subtitles. The counts refresh after every probe and nightly fetch, also in safe mode.
- Fixed: a non-English metadata language no longer makes every TV refresh fail (the Skyhook proxy only answers English; titles come from TheTVDB), and a source refusing one request (400/404) no longer counts as an outage that blocks a refresh.
- Fixed: a film's file shows its chapters and colour depth on the work page.
- Fixed: comic folders named like `Series/Volume 01 (1961)` with files named only by number now take the series from the folder above, so the exact title and year offers Confirm.
- Fixed: a held import folder whose series matches by exact title and year keeps its Confirm button after the import is stored (the stored suggestion dropped that evidence).
- Sonarr import: release profiles become the series' own release filters (required, ignored and preferred words; profiles with tags apply to series carrying them).
- Sonarr import: scored custom formats made of one release-title expression become preferred words (worth the score in the series' quality profile).
- TV libraries can be filtered by original language.
- A downloaded subtitle is checked against the video's audio (speech against cue times, ffmpeg) and moved when it is late or early; the measured shift is kept with the track.
- Every subtitle Solarr writes appears in History as "Subtitled" (provider, score, and how far it was moved).
- Settings > Subtitles > Import from Bazarr: read an existing Bazarr's language profiles and enabled providers (read only) and carry the ones you pick into library subtitle profiles and provider switches (Subdl/Subsource keys are taken over; OpenSubtitles still needs its own account).
- A series refresh is now skipped (and retried later) when any source its record was built from, including Kitsu, MyAnimeList, AniDB, IMDb, OMDb or fanart.tv, is down, instead of dropping what only that source supplied. A library with several sections no longer answers 404 when it remembers the last level you looked at.
- The work page Subtitles panel shows how far a downloaded subtitle was moved ("moved -2.5 s").
- Video work pages list each file's subtitles (embedded streams and sidecar files, with forced and hearing-impaired marks) on the Files tab; videos are probed once more to read them.
- Following an audiobook author also brings in the titles only Audible's store lists.
- Music: a folder of Various Artists tracks that kept their original albums' tags stays one unit instead of splitting per track.
- Music video and concert video libraries count their works as videos (not albums), and a work with no parts no longer shows an empty parts table.
- Libraries with several sections of one type (scenes, movies, JAV): the Add and command-palette chips name each section by its kind instead of repeating the type's noun.
- Work pages: rating chips name their source ("Rotten Tomatoes audience", "Metacritic users") instead of a raw key, and a book's file row no longer asks for a video picture that answers with an error.
- Library suggestions: a work made for children goes to the library limited to ages 12 and under when another library's rule claims it as well.
- Settings, Scheduler (expert level): the worker count of the search, acquire, metadata, scan, files and housekeeping pools can be changed; it applies after a restart and overrides config.yml.
- Music: a download or import whose tracks the album already holds is judged track by track before anything is placed; a track that does not strictly beat the owned file (a tie keeps yours) stays in the download folder with a "not an upgrade" reason, the better tracks are placed and replace the owned ones, and an album with no better track waits in the review queue. A same-format upgrade (a 320 kbps MP3 over a 128 kbps one) no longer fails the import on the file name it shares with the owned track.
- TV: a download that would replace an owned episode is now judged by the quality profile before anything is placed; one that does not strictly win (a tie keeps your file) is turned away with a "not an upgrade" reason and recorded.
- Adult: a scene whose title holds the same words in another order (performers swapped) on the same day and studio is placed as a loose match.
- Documentation: why the image keeps Mesa with LLVM (AMD hardware encode).
- The statistics rollup no longer waits for a disk turn: it reads only Solarr's own databases, so it stays out of the shared disk queue that imports and scans use.
- A video's file chip on the work page shows its colour depth and chapter count (or "no chapters") once the file has been probed.
- Renaming a library renames a crossover file's second path too: each series names its own copy (one move job per path), and a crossover's members can be put in a new order without rebuilding it.
- A library target now judges a video's colour depth (a 10-bit target is not met by an 8-bit file) and whether it keeps chapters; the probe records both, so videos scanned before need a re-probe to be judged on them. The encoder preset stays a transcode setting only (a file cannot tell it).
- The unidentified-files queue and the franchise passes no longer name a media type in their queries: a type says through the registry whether attaching a file to an episode identifies it.
- Play on a work with several files (a series, an audiobook in parts) carries on in the file you last played, at its second, or in the next one once it is finished.
- Leaving a work page while its video plays inline moves the player to the bar and carries on from the same second instead of restarting at 0:00.
- Emptying the recycle bin and removing orphaned previews now take their disk turn one entry at a time instead of holding the disk for the whole run, so imports and playback are not starved behind them.
- Interface text: about eighty help lines, tooltips and messages that were still written into the screens in English now come from the one text catalogue, and the coverage check catches phrases with punctuation too.
- Adult: a film or scene candidate in Review keeps its studio and year, so the Review list shows them.
- Episode titles follow the metadata language through TheTVDB as well: when the language is not the show's own, a refresh takes TheTVDB's translated titles (about 37 languages).
- A Sonarr import now remembers which Sonarr episode each of your episodes is (link only; nothing is sent back to Sonarr).
- A manual import that strictly beats an owned file now replaces it right after the files are measured (old file to the recycle bin), the way a download does, instead of waiting for the nightly check; a tie or a worse file keeps the owned one.
- Authors and other people shown in a native script follow the metadata language: when Wikidata knows the person, opening their page shows the name in your language and keeps the old spelling searchable (names you typed are left alone).
- Work pages no longer log failed requests for a film preview picture or a reading position that does not exist yet; the server answers "none yet" with 204.
- Comics: the series a folder year names now outranks a same-titled series of another year even when the provider spells the title with accents, and one unidentified series costs one provider search per scan instead of one per folder.
- A reverted import no longer shows its units as "waiting".
- Series: episodes the provider no longer lists but your library still holds a file for are kept and listed on the series page (facet "Episodes the provider no longer lists").
- Sonarr import: the tags a series carries in Sonarr become labels on the series Solarr creates.
- Anime: an episode file is named with the stored absolute episode number ({absolute}) on import and rename; it was always empty.
- Scenes: a library can write Jellyfin and Kodi files (an nfo with performers, studio and ids, and a poster, beside each file), like movies and series.
- Change File Date: movies now really take their cinema release date as the file date on import (the setting existed but nothing applied it), and scene and book libraries get the same setting (off by default).
- TV (and every work list): a quality profile filter next to the existing genre and network ones, in the custom filter menu.
- Adding a work no longer waits for the slow providers (Wikidata, MDBList, OMDb): the add asks the fast ones and a low-priority job fills in the rest, for every media type that has a source order.
- Books and audiobooks: a book Open Library does not know gets its Wikidata item (and so its Wikipedia link) by ISBN.
- TV: following a person that no provider gave a TMDB id (an actor a library credits) finds their TMDB profile by exact name, and the series page shows an air time with no known zone as "(zone unknown)".
- Scan: movies, episodes and adult scenes fingerprint a batch of files up to "Videos hashed at once" at a time (default 2) instead of one by one; the category-count sweep logs any library that takes over 10 seconds.
- Import: unit shapes and evidence signals read as words instead of codes, a skipped unit shows no 0% confidence, and a session that only skipped files no longer offers a library to assign; a filtered People list says no one matches instead of "Nobody here yet".
- Conversion: 'Transcode now' on a file whose library cannot convert it says which library and what its target is missing (for books: set the container to epub).
- Comics: a folder whose year matches none of its series' runs is attached to the only run of that title once the files fit it (issue count, numbers, language, publisher); each archive is opened once per match.
- Activity: jobs list a readable name and state and a relative created time instead of raw type keys and ISO stamps; Unidentified shows relative times too.
- Discover: with recommendations switched off the libraries list is empty instead of an error, so no page logs a 404 any more.
- Import: after a manual commit or a revert the session's committed, waiting and byte counters are right at once.
- Settings: the media server push wait and the played-at share can be set from Settings -> General.
- Music: the library scan identifies through the same Matcher as the import; a folder of singles named after the compilation that collects them ("Artist - Best Of (Year)") is now found as that compilation by a scan too, not as its singles.
- Movies: import and library scan identify a film by one and the same match; an import whose file name finds no film now also tries its folder's name, as a scan already did.
- Web interface: every screen takes its text from the i18n catalogue, and a test fails on a new English phrase written into a screen.
- Web interface: the library, people, file and work screens take their text from the i18n catalogue.
- Web interface: the settings screens take their text from the i18n catalogue.
- Web interface: drafts seeded from loaded settings are right in the first paint, dates compared against "now" refresh by the minute, and media-type icons render as components (React Compiler lint fixes, no change of behaviour intended).
- Web interface: the import form and the dashboard sections and tiles take their text from the catalogue.
- TV: following an actor now also lists the series Wikidata holds them in the cast of, beside TMDB and TheTVDB, so a series either misses is still offered.
- Music: when a recording is released both as a plain single and as a "feat." single, the artist credit in the file's tags now picks between them.
- Comics: an issue, volume or chapter a file names that the provider's list lacks is now placed as a local part (monitored off, flagged local) under the matched series, and a later provider refresh adopts it.
- TV: a multi-episode file whose name lists fewer titles than its range is wide (S01E15-E30 and three titles) now holds as many episodes as titles, as Sonarr maps them, instead of sixteen.
- Movies: when the provider's best hit of a name is a year off the folder and a lesser namesake has the folder's exact year, and the file's length cannot tell them apart, the file waits for a person (both are listed) instead of taking the lesser film.

- Take back a wrong match: the work page has a "Take back this match" action that detaches the folder's files from the work and lists them under Unidentified, held there so no scan matches them again until you place them (new endpoint POST /library/unmatch).

- A full rescan no longer reads again a file that is measured, placed and untouched since (same path, size and modification time): on a share it costs a fraction of the first scan. The first full rescan after the upgrade records the times.

- Counts read correctly in the singular: "1 file", "1 show" on the dashboard, in dialogs and messages (the text system now picks the noun by the number).

- Movies: a film a media server matched to a namesake of another year than the folder names is no longer taken on the server's word; the name decides.

- A file the media probe cannot read is now listed under Unidentified and asked about again on the queue's back-off, instead of being ignored for good until its folder changed.

- Scanning a library with a very long series (daily news shows with thousands of episodes) no longer holds the library database for seconds: a season recount read the series' whole episode list once per season, it now reads it once.

- Pages that need a provider answer no longer wait for the metadata cache to be written: the write runs behind the answer, and writes made for a person's request overtake a scan's queue of bulk writes.

- Metadata providers: a "not found" answer is now remembered for twelve hours for every provider, so a view no longer re-asks a provider about a title it just said it does not have.
- Crossovers: episodes of two series whose video files show the same pictures are now suggested as one broadcast even when the two series list them under different titles or days; on the same day they are linked without asking, on different days (often a copy filed under the wrong series) you decide. Files that look alike now count a little further apart (medium level), measured on a real library.
- TV import no longer files a download under another episode because its picture resembles that episode's file: episodes of one series that share an opening and a length can look identical to the picture hash. A download is judged a copy only of the episode it is named as.
- Similar videos no longer warns about different episode numbers when the files belong to two different series (a crossover or one video filed twice); the warning stays for files of one series.

- "Run now" on a scheduled task starts its job at once also when that job is waiting out a retry delay or its minimum gap.
- Subtitles: a subtitle beside a film or episode is no longer offered for a file whose name merely begins the same ("Show E10.srt" for "Show E1").
- Importing a folder of loose films: each film is compared with what its own name matched. Before, all of them were compared with the last one's match, so correctly identified films waited in Review.
- Importing: "Commit all" goes on after a restart in the middle of it, and starts much faster on a large session; an archive stops unpacking when the disk runs full instead of filling it.
- Moving and renaming: when the library refuses a file's new place, the file goes back to its old name instead of staying at the new one unrecorded; the check of a long copy stops when the program does.
- Startup check of the databases: a stop, or a disk that does not answer, during the check no longer has a healthy database replaced by an older backup, and a damaged database without a usable backup stays in place instead of the next start beginning empty. A backup that failed half way is removed instead of being listed.
- Recycle bin: deleting, restoring or purging a file on a root folder that is not mounted is refused, instead of the file being taken for already gone and forgotten.
- Merging two artists or two albums keeps everyone's hearts and the link to the *Arr item. Undoing an album merge now gives each album its own files, hearts and tags back, and also works when a file was removed in between.
- Artists: an artist whose name a provider corrected also moves in the artist order of their albums.
- Genres and tags in Cyrillic, Japanese and other scripts are tags of their own; they all ended up as one before.
- Duplicates: the search for the same recording needs far less memory and time on a large library; moving a large library no longer slows down with every file.
- Databases kept in RAM: what a killed or crashed container had written last is no longer lost at the next start.
- Indexers behind FlareSolverr: a solved challenge is remembered between searches, so only the first search waits for it.
- Egress proxy: when its address cannot be read, requests fail instead of going out without the proxy, and the address with its password is no longer written to the log.
- Download clients: one client whose stored password cannot be read no longer stops searching and queue updates for all others.
- "Search monitored" goes on with the other seasons when one season's search fails.
- Backups: a scheduled backup and "Back up now" at the same moment no longer spoil each other.
- After restoring a backup, tasks you had paused stay paused.
- Moving many works to another library goes on when one of them cannot be moved, and lists it with the reason; the preview counts the works before it against the free space.
- Duplicates: when linking a duplicate fails at the last step, the original files are put back.
- Books: a book is no longer filed under another author's book of the same title, illustrators and editors are credited as such, and "Add" finds books further down a provider's list.
- Podcasts: episodes published after Solarr started are recognised; a show's feed is read again after a day.
- Searching MusicBrainz for a name with "/", "?" or ":" works.
- Comics: when a provider does not answer, a scan waits for it instead of filing the series as unknown. A series two providers list is matched without asking, and one only a custom provider knows is no longer added twice.
- Comics: one-shots and graphic novels are found, imported and scanned without an issue number in the name, short titles are picked up from RSS, and a complete pack is accepted when only one issue is missing.
- Comics: "Future" no longer monitors a manga's whole back catalogue, and does monitor the next issue of a series whose issues are all out. Finished series are no longer refreshed every day.
- Comics: a damaged archive is refused at import instead of replacing a good file; file names can use the quality, the issue's title and its year; ComicInfo of a file with several issues is written once, with their range.
- A book or comic no provider knows stays marked as unverified when its folder is scanned again.
- TV: packs of several seasons ("S01-S05") are found for the seasons in between too, not only the first and the last, and their size is judged over all their episodes.
- TV: a library with its own season folder format gets a new season beside the others instead of inside one of them, and `tvshow.nfo` and pictures go into the series folder.
- TV: a series you removed and excluded is no longer brought back by a franchise you follow, and following an actor for new series no longer adds old ones or guest parts.
- TV: taking one series out of a collection no longer splits up the rest of it.
- TV: a `tvshow.nfo` above the season folder identifies a download; two files of one episode in a download are both kept instead of the import failing.
- TV and movies: `.nfo` files in other character sets, or holding only a link to a provider's page, are read.
- Statistics count only files that are really there: a file gone from disk, a second path of the same file and optional extras no longer distort sizes, counts and gaps.
- Wanted no longer lists an episode, book or issue whose date is only a year that has not begun.
- Large libraries: refreshing a series, finding crossover episodes and storing credits no longer read whole tables.
- Merging two libraries keeps the media server mapping, and webhooks limited to the merged library follow it to the new one.
- Live updates come back by themselves after a restart behind a reverse proxy; a page no longer stays frozen until it is reloaded.
- A restart of Solarr no longer shows the login page to people who are signed in.
- Copy buttons (calendar link, API key, webhook token) work over plain HTTP too.
- Passwords inside proxy addresses, media server and webhook settings are sealed on their way to the server like other secrets.
- Saving a video profile keeps its further targets, and saving a library's settings never puts back an older profile.
- Sizes read the same on every page (binary units), and the blocklist shows more than its first 100 entries.
- Calendar: no empty extra week in the month the clocks change. Command palette: the chosen entry stays in view.
- Deleting a crossover event asks first.
- New: the name, address and key of an indexer or download client can be changed after it was added.
- Fixed: adding a client or indexer whose companion could not be added no longer adds it twice on the next try; an import of more than 200 units shows all of them.
- Fixed: Discover and the defective files no longer ask without end for a page that fails, and a failed action says the server's reason.
- Fixed: the bell shows every failure, also when a hundred downloads came after it.
- Fixed: a page or setting that cannot be read says so instead of looking empty or switched off; tags and release filters can no longer be wiped by saving after a failed read.
- Fixed: a setting edited just before leaving its page is saved.
- Fixed: trying again after a library, media server or folder was only half added no longer adds a second one. In the setup assistant, removing Prowlarr really removes it, and two apps of one type get libraries of their own.
- Fixed: the player keeps your place when a file has to be converted, and seeking starts one conversion only.
- Fixed: turning PDF pages quickly no longer leaves a blank page, the arrow keys work inside an ebook, and typing in the search field no longer turns pages.
- Fixed: Similar videos suggests the largest file when no quality target decides, and changing the choice cancels a pending delete.
- Fixed: free space no longer counts folders that are offline, and a mixed library's figures include all its types.
- Changed: accounts that may add see the Add button for people too; removing a provider definition and making a new webhook token ask first.
- Fixed: missing tracks of an album that is out read "Not out yet", and music placed by hand from the import page stayed without cover and artist details until the next refresh.

## 2026.12.2.1926 — 2026-12-15

**Upgrading from 2026.12.1.1816**: the databases upgrade in place on the first start, one migration each (take a backup first, as always). settings.db rebuilds the library table for sections; jobs.db adds the retry back-off; library.db adds follow read times, kept works, recommendation credits, the merge log, kept tag counts (filled once from the existing tags) and units waiting per import session, and replaces the old video frame hashes with Stash phashes, which the probe sweep takes again for every video in the background.

- Security: every Go module and web package updated to its newest release (fixes a zstd decoder panic, and the cross-spawn, minimatch and xmldom advisories); the PDF reader runs on PDF.js 6, and builds now fail on any known vulnerability.
- A book whose record says nothing of being a translation (no language, original or series) is folded into the author's book it translates when another provider lists an edition with its title in a language the libraries do not read; a foreign ISBN registration group backs this up. A book no provider explains stays listed, and every fold can be undone.
- Measuring a disk now finds a large file deep in the folder tree (artist/album, studio/scene) and shows that read's own speed as the root's throughput, not an average over the minute.
- The picture hash and preview backfill of videos already in the library now runs only while nothing else uses their disk (no import, stream, or other job on it); a newly imported video is still hashed at once.
- A series lists one book per place whatever language an edition is in, and only books in the library's languages (a German edition of part 2 is no sixth member); a translation that names no original title still folds into the original by its place in the series.
- A book author who has an Open Library key but no Wikidata item is read for their ids when their page opens and by the weekly people refresh, even though they already have a biography.
- Settings > Discover titles each category of a library by its kind (Movies, JAV, Scenes) when several share a media type, so every category has its own labelled Recommendations and Add automatically switches.
- Undoing a merge restores a file both works held, and the wanted items and files attached to the merged work (its numbers were decoded as floats, so shared files were taken for moved ones).
- Settings > Disk > Measure now for timings runs in the background (a share with many root folders takes minutes): the button answers at once and the card refreshes while it runs; Throughput now shows for a measurement that crossed a minute boundary.
- The scheduler's longest runs and history name every background job by its schedule entry instead of an internal type.
- Cropping a person's picture opens in their round shape even when a crop was saved earlier in another shape.
- A book author found by name now remembers their Open Library key (so their books are paged completely and their other ids can be read), and the author's list adds the works Wikidata credits to them.
- A work page lists the merges made into it with an "Undo merge" button; the merged work returns with the files, ids and credits it held (not its play history, and not wanted items folded onto the kept work's own).
- Book series now also list Audible's books of the series (audiobooks) and join the works you hold to their series by provider id, else by title and author; a translation Open Library names as one is folded into the original work you hold, through the logged merge that can be undone.
- Background work no longer retries what keeps failing: cover lookups that failed and TMDB season titles that do not exist are left alone for a day, then a week, then a month.
- A book author's page now carries the ids Open Library knows them by (Wikidata, Goodreads, VIAF, ISFDB), and the author's "also wrote" list adds Hardcover's books and leaves out translations into languages the library does not prefer.
- A book or audiobook held twice under another id (a second ASIN or ISBN: same title, same author, same series position) is merged into the earlier copy, and the merge is logged so it can be undone; a series collection also lists a series Wikidata knows by name when none of its books carries an Open Library id.
- Settings > Discover shows one card per library: language and exclusions are set once for the library, and each of its media types has its own "Recommendations" and "Add automatically" checkboxes.
- A person page links every id it knows at the provider (Open Library, Hardcover, Goodreads, Audible, ISFDB, VIAF, Wikidata and the others), not only four.
- A book series no longer lists its audiobooks under the book collection: works filed under another format's collection move to the collection of their own format on the next refresh.
- A person page now shows the picture you chose; the crop for a person is square with a round overlay, the additional images open full size, and the image viewer retries once when a picture fails to load.
- Settings > Scheduler overview now lists the five longest single runs of the last seven days (task, start, length, finished or yielded or failed), and the heat map names the schedule entry a job runs under; the same overview is a new "Scheduler" tab in Statistics.
- Settings > Disk > Measured timings has a "Measure now" button: one root folder at a time it reads 20 directories with stats and up to 64 MiB of one large file, so Recent, Throughput and Baseline have figures without waiting for work.
- The category counters no longer take two hours per run: the duplicate and "belongs in another library" figures for Manage > Files moved to their own daily task ("Library check figures" in Settings > Scheduler, off at startup), a library's check is read once for all its categories, and moves, imports and additions queue at most one recount per five minutes.
- Background sweeps no longer hammer what keeps failing: a picture that could not be fetched is tried again after a day, then a week, then a month (it was retried every pass, over a hundred thousand failures a day); a long job that yields without getting anywhere waits longer each time; a burst of finished scans queues one picture sweep per half hour. jobs.db gains an `item_retry` table.
- A library scan that is cut off by its time slice now keeps its place after the folders it had passed, so the next slice carries on instead of walking them again (a scan that never finished kept the server busy all day).
- Clicking a cover, a person's photo or a collection cover opens it at full size (the provider's original, not the 1000 px copy) in an overlay; Esc or a click closes it, and a link opens the original in a new tab.
- Covers and photos from any site your library already lists for a title or person (a studio's own CDN, for example) now load in every media type instead of staying blank.
- "Also known for" on a person page now retries when a provider hiccups, shows that it is looking, and offers "Try again" instead of silently showing nothing.
- Two collections with the same name that hold a work in common (a series listed by both MusicBrainz and Wikidata) are now folded into one by the periodic franchise link pass.
- Pausing "Attribute probe" in the scheduler now also holds the probe jobs a library scan queued, not only the ones the schedule started.
- A person page, and a collection page, no longer wait behind a running scan or startup work: the few writes they cause run at interactive priority, and the "also known for" list looks up only the person's own credits in the library instead of reading every series held.
- A folder holding only plain-text, HTML or Word files is now reported as such ("these are not taken as books" in a book library) instead of as an unfinished download.
- Import sessions no longer count a unit as committed when no library could take it yet (no root folder, an episode not yet aired): such units show as "waiting" with their reason and add no imported bytes. Schema: `import_session.units_waiting`.
- A folder with nothing to import in a book library now says it found no ebook, audio or video (it used to say only audio or video).
- A person's "Also known for" and a movie collection page open faster: the library side is read in one query instead of one per credit or film.
- Metadata answers from TMDB, TheTVDB, Wikidata and Hardcover's series lists are kept for a week: collection, series and person pages open from the cache, a stale answer is shown at once while it refreshes, and the last good answer is kept when a provider is down. "Refresh" on a work still asks the providers again.
- Settings > Libraries counts a section in its own words (a Movies section says "0 movies", not "0 scenes").
- A new episode of a show whose library folder carries an id (for example "Show {tvdb-123}") is placed in that folder instead of a second one.
- A download holding a byte-identical copy of an episode the series already has is skipped as a duplicate, even when the held file is below the quality cutoff.
- A comic series found past a folder year weighs the files' language, issue numbers and publisher as well as their count before it is committed.
- A comic folder whose year names only an other-language edition now finds the same series in your language at another year, instead of stopping in Review.
- A followed comic creator's series are also read from Metron (with an account) and joined with ComicVine's.
- A podcast or news folder held for review carries its show as a candidate and Commit anyway adds it; ThePornDB's Discover feeds say they cannot be read instead of failing.
- The status bar no longer shows a failed download older than a day as the latest one, and FansDB scene searches that the server fails with its own index error are retried as text queries.
- Comic identification review lists the series of the files' year before a series of the same title that began years away.
- Duplicates opens at once from its last scan ("Checked <time>") and scans again in the background instead of waiting minutes on a large library.
- Films, series and books whose description comes from Wikipedia now show the Wikipedia link (the Wikidata item was dropped when sources were merged); it appears at the next refresh.
- Settings > General has the "Follows read per sweep" field (how many followed people, labels and studios one sweep reads; 0 reads all).
- Belongs elsewhere answers at once from the last check ("Checked <time>", Check again) and recomputes in the background, one library at a time, so a large library no longer waits a minute or more; Keep here shows at once, and long lists scroll without drawing every row.
- A mixed library's All list has a chip per section (Scenes, Movies, JAV) instead of repeating the type's name, a section's level is named in its kind's own word, and parts are counted in the kind's own word (no more "1 of 1 tracks" on adult works).
- Page titles no longer hide under the toolbar's controls on a narrow window.
- Transcode now also converts a comic or an ebook in a library whose target converts them (it answered "no audio or video target").
- A collection two providers name (a soundtrack series and a franchise) is merged into one when either one's id is among the other's, not only when their members overlap.
- Discover offers nothing to a library that only reads what is on disk (Podcasts, News), and spoken-word albums go to the first audiobook library that is searched, never to a podcast one.
- A library with sections says which is which: the Libraries settings name each section by its kind (Scenes, Movies, JAV), and person and studio pages head each section with its kind and count it in that kind's own word (a Movies section says movies, not scenes).
- Discover favourites now boost music artists, albums and book or audiobook authors too, not only films, series and adult feeds. People sorted by number of works or latest (about four times faster on a large library) and the work file-details panel load faster (new phash and credit indexes in the library migration).
- Choose image now also works for studios and networks (the logos providers named, kept over refreshes), and for works of every type that has stored provider pictures.
- A list that reopens on a remembered letter or status (people, organisations, works) now says so in a chip above the grid, with one button that shows everything again.
- Library tag filter counts answer at once and are always current (kept per library as tags and works change, a daily Tag counts task repairs any drift; schema: the library migration adds `category_tag_count` and its triggers), and a video that is not on disk (root unmounted) is no longer recorded as unreadable by the phash pass.
- Stash phash is now the one video hash, taken for every video by default (Storage, Duplicates switches it off): the duplicate finder, the import's duplicate check, crossover episodes and scene recognition all use it, and the own multi-frame hash and its tolerance setting are gone. It reads 25 frames per file, about five times the old cost, so a large library takes hours the first time. Files that are truncated and cannot be decoded stay unhashed. Schema: the library migration drops `video_frame_hash` and copies phashes already taken into `media_object.phash` (dev databases need the library migration edited in place).
- Discover ranks a film crediting a favourite actor three times higher too: each film's five top-billed cast are stored with the recommendation at refresh.
- The dashboard no longer shows "Loading" for seconds on a large library: the recently imported list reads the newest arrivals directly instead of sorting every work.
- Discover ranks an item that credits a performer, studio or TV network you favourited three times higher, for you only. Adult recommendations carry their performers and studio and every item its networks. Schema: new table `recommendation_credit` in the library database (dev databases need the library migration edited in place); the pool fills the credits at its next refresh.
- Belongs elsewhere has a Keep here button on each row: the work stays where it is and later checks stop suggesting a move, and a work moved back to its old library is kept the same way. Schema: new table `check_kept` in the library database (dev databases need the library migration edited in place).
- Choose image on a performer (any media type) now lists every picture the providers stored for them, not only a music artist's, and the current tile shows the provider portrait when none was downloaded yet, so it can be cropped.
- A library can hold sections: further kinds of a media type it already has (one Porn library with Scenes, Movies and JAV, each with its own folders, quality profiles and naming). The sidebar lists a row of works per section, then Discover, Collections, Performers and Studios once for the whole library; people and studios span every section, and a film or JAV file is suggested into Movies or JAV rather than Scenes. Add a section under Settings > Libraries > the library > Add type. Adult Movies and JAV call their works Movies. Schema: the settings migration `0079_library_sections` rebuilds `category` with uniqueness over media type, name and kind.
- Discover is a sidebar entry of each library, above Collections, and no longer a tab of the library page.
- Best match no longer turns a music folder into a podcast show: a Podcasts or News library asked to take a folder another library was unsure of adds a show only when its feed lists one of the files, the library already holds the show, or the files' tags mark them as podcast episodes or name the show's author.
- A film or series the adult screen lists under Check > Belongs elsewhere can now be moved into the adult library in one go (Move…): its files move there through the usual move engine, the film or series is removed from its library once they have, and the adult library identifies the files as scenes or holds them in Review. Storage > Folders lists the move with a Move back button that returns the files to their old paths and files them as the same film or series again.
- Adult: a scene file whose name and oshash place it nowhere now gets Stash's video fingerprint (phash), taken once in the background, and is looked up by it at StashDB, ThePornDB, FansDB and Whisparr's metadata server. A match within 2 bits places the file; a farther one (up to 8) is suggested in Review as "found by its video fingerprint". The phash is computed exactly as Stash computes it. Schema: new table `media_object_stash_phash` in the library database (dev databases need the library migration edited in place).
- Adult: a performer's page says how many titles of each lane (Scenes, Movies, JAV) the library holds out of all the providers list, and a studio's page now lists the studio's whole catalog by lane, as a performer's does.
- Following an author now also lists the author's books at Hardcover (when a Hardcover token is set) next to Open Library's, merged by title and year, so a book only one of them knows is still brought in.
- Following an actor, director or writer now also lists the series TheTVDB credits them with next to TMDB's, merged by title and year, so a series only one of them knows is still brought in; the person page lists such series under "known for" too.
- Pulling performers and studios from a Whisparr is much faster: the pull links each one by the name and ids Whisparr holds instead of asking the metadata servers about every performer, and their details and catalogs are read afterwards (the performers sweep, the follow sweep, or when their page is opened).
- Following an artist now always brings in every album a connected Lidarr lists for that artist, also the singles, live and compilation releases the follow's release-type filter would leave out, and albums MusicBrainz's list lacks.
- The follow sweep reads at most 100 follows per run (setting "Follows read per sweep", 0 reads all), the longest unread first, so a library with hundreds of followed people no longer spends hours in one sweep; the rest are read by the following sweeps. Schema: new table `subscription_read` in the library database (dev databases need the library migration edited in place).
- A provider that is backing off after errors no longer stalls imports and scans for minutes: background work waits at most 10 seconds, then leaves that file for a later retry; what you open in the interface still waits up to 2 minutes.
- A performer added from one server is now found at ThePornDB by exact name (and birthday), so their full catalog there is followed too. A person page's library heading showed only the credits loaded so far ("28+"); it now shows the real count while the rest loads.
- Following a TV actor, an author, a comic creator or a label adds up to 200 titles a run (it was 5, or 25 for a back-catalogue follow), and an author's page lists up to 500 other books read from up to 2,000 of their works at Open Library.
- Whisparr v5 connections: performers, studios, scenes, films and JAV titles are read by their ThePornDB ids (v5 keys everything by them), so a migration or monitoring pull from a v5 instance lands on the right works; a v3 connection is unchanged. JAV titles can be added from ThePornDB.
- Adult: a performer's or studio's catalog is now read to the end from every source (StashDB, FansDB, ThePornDB scenes, films and JAV, and Whisparr's metadata server) and merged into one list, instead of the newest page of one server. A follow adds the whole catalog in batches of 200 (titles from before the follow stay unmonitored unless you asked for the back catalogue), and a performer's page lists every title the library lacks, grouped as Scenes, Movies and JAV.

## 2026.12.1.1816 — 2026-12-06

**Public beta.** The core functionality and the database schema are confirmed stable. From this release on, every
version upgrades the databases of the release before it in place.

**Upgrading from 2026.11.2.1311** (2026-11-22)**:** the databases are upgraded on first start, after a backup of each.
On a large library this takes a few seconds: audio fingerprints move to a table of their own and the *Arr import history
keeps only what a revert needs. Libraries get ids that are never reused, API keys a lifetime, searching one share per
library, and the provider cache a table for IMDb ratings. Everyone signs in once more, because the session cookie is now
named per instance. Existing libraries keep their settings; the new defaults below apply to fresh installs and new
libraries.

### New media types

- **Comics and manga**: libraries of the kinds Comics, Manga, Adult comics and Hentai. Series, issues, volumes,
  chapters, annuals and collected editions; ComicVine, Metron, the Grand Comics Database, MangaUpdates, MangaDex and
  Wikidata as sources; searching and importing downloads; a Pull list in the calendar; Kavita and Komga files written
  beside the archives; comic files converted to a CBZ target. Kapowarr and Mylar3 series can be imported.
- **Podcasts and news**: an audiobook library of the Podcasts or News kind holds shows like a TV series holds episodes.
  The show's description, cover and episode dates come from Apple's podcast directory and the show's own feed;
  episodes are dated from their tags or file names and play in the browser. Nothing is subscribed to or downloaded yet.
- **More library kinds**: music (General, Classical, Soundtracks, Kids, Live and DJ mixes, Concert videos, Music
  videos, with an artist's music videos and concert films), TV (Sports, News, Game show, Talk show), audiobooks
  (Audio drama, Lectures and courses, Non-fiction), books (Light novels, Magazines, Adult fiction) and adult.
- A library can hold several media types in one folder (an anime library with series and films); each file goes to
  the type that fits it.

### New features

- **Transcode** is its own page under Manage: overview, a queue of the next 20 files with what holds each back, every
  file's verdict, history and settings. *Transcode now* on any file, live progress, conversion filters with levels,
  two new orders (furthest over / closest under the target), Intel QSV decoding on the GPU, ebooks converted to EPUB,
  files on read-only folders converted to a writable one and restorable.
- **Discover**: recommendations per library from TMDB, AniList, Last.fm, ListenBrainz, Deezer, Audible, Open Library
  and more, with automatic adding, ignore lists and a page per item you do not have yet.
- **Built-in reader and player**: Read for comics, EPUB and PDF in the browser; a Play or Read button on every work
  page with a start card that plays in place; an audio-track menu for videos with several languages.
- **Setup assistant** rebuilt as a stepper, with connection tests that say what to fix and an *Arr import step that
  offers the Prowlarr key when indexers come through it.
- **Navigation**: a command palette (Ctrl+K or /), keyboard shortcuts, a notification bell, one header with
  breadcrumbs on every page, Compact density, settings that save themselves. Manage gathers Connections, Files
  (Import, Unidentified, Duplicates, Defective, Belongs elsewhere, Recycle bin), Transcode and Statistics.
- **Statistics**: charts per minute and per hour of Solarr's own CPU, memory, disk and network traffic, GPU use,
  cache hits, transcodes, downloads, and per library how its files sit against the target size.
- **Age limits**: one age scale on every work, a maximum age per account and per library, applied to Discover too.
- **Preset filters** on every library index (Available, Missing, Wanted, Missing items, Unmonitored, Needs
  transcoding, Downloading, Not yet released); sortable and resizable table columns, widths kept per account.
- **Searching**: one page for the automatic search with an editable split over new releases, gaps and upgrades and
  a share per library.
- **Connections**: Readarr import; import lists for movies, music and books; Emby, Komga and Stash told of new files;
  Jellyfin, Audiobookshelf, Calibre, Kavita and Stash usable as metadata sources; outgoing webhooks with presets for
  Discord, Slack, ntfy, Gotify and Apprise; your own metadata providers, indexers and download clients as YAML files.
- **Metadata**: Wikidata for music, films, series, books and comics; Kitsu, MyAnimeList, AniDB, IMDb, OMDb, Last.fm,
  Discogs, ListenBrainz and Deezer ratings; fanart.tv and Apple Music pictures; synced lyrics from LRCLIB; a metadata
  language setting; picture cropping with a box locked to the shape the picture is shown in.
- **Accounts**: API keys with a lifetime, managed per user by administrators; "Stay signed in" for a year; an option
  to allow unsafe passwords.
- **Libraries**: deleting a library removes its records (files on disk are never touched); folders and further media
  types can be added to an existing library from Settings > Libraries.
- **Fresh installs** start with the **Nord** theme, RSS sync on, keyed metadata providers off until a key is saved,
  "Delete empty folders" on and file dates set to the release date.

### Recognition and import

- Best match imports offer a folder to the next best kind of library before leaving it unmatched, and keep spoken
  word, comics, short clips and adult releases out of the wrong libraries.
- Download folders: release-group promo clips, season folders, loose episodes, films named with their year or in
  their own language, compilations and albums matching two releases equally are all read correctly; a folder with
  nothing to import is listed with its reason.
- TV episodes follow an episode title in the file name over a wrong number; similar films are told apart by length;
  adult scenes match more naming styles.
- First scans are several times faster on network storage and with Wikidata, and a slow read no longer leaves a
  healthy file out of the library.

### Faster and smaller

- The library database is markedly smaller and faster: audio fingerprints no longer sit inside every file's row (on a
  library of 330,000 files that row table shrank from 860 MB to 40 MB, and passes over file measurements run about
  ten times faster), two duplicate indexes are gone, and reads use memory-mapped I/O.
- *Arr imports, including companion mode's hourly pulls, record only the items they created or parked (what a revert
  undoes) instead of every matched item on every run: one write instead of tens of thousands per pull, and on a large
  library about 200 MB less.
- A database's write-ahead log is trimmed back to 16 MB once it has been checkpointed, instead of keeping the largest
  size it ever reached (a live instance carried a 4.7 GB log).

### Fixes

Hundreds of smaller fixes, among them: album and show counts in the sidebar and on the dashboard no longer drop to 0 after the nightly count; the status bar shows only what is happening now and counts only Solarr's own
downloads; errors are no longer reported as success; request bodies and options are validated strictly; ebooks and
archives are never written truncated; a blackhole download that resumes writing is no longer taken as complete;
removing a title also removes its running downloads; tabs and filters keep their place.
