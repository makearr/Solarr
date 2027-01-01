# Configuration export and import (F9)

> **Level: 🟡 Advanced.** Export and import your settings as YAML.

`GET /api/v1/settings/export` renders configuration as YAML; `POST /api/v1/settings/import`
applies it.

## What the document carries

Policy, and nothing else. Accounts, password hashes and API keys are absent: an export is
attached to bug reports and committed to repositories, so anything in it ends up somewhere
public.

Identifiers are absent too. Rows are matched on natural keys — a category by media type and
name, a root folder by path — so a document from one install applies to another, where the
numbers would mean different things.

The `settings` block carries the scalar settings that have a name of their own, as one flat group,
always written whole on export. On import **only the keys a document names change**; the rest keep their stored
values, so a hand-written block of one key cannot switch sign-in off. Keys that only mean
something together -- the network group, the cache budget, the priority weights -- are asked for
by name when a document names some of them but not all. `import_transfer_ladder` absent keeps the
stored order. A non-empty `network_allow_cidrs` is checked against the importing request's own
remote address the same way `PATCH /network` is (Invariant 89) -- an import with no real caller
address to check refuses conservatively rather than risk a lockout it cannot verify.

An `instance_settings` block carries every other stored setting by its setting key (worker pool sizes,
picture sizes, streaming, node waits, history retention and so on). A key an import does not know, or one
that belongs to the install (a credential, the instance id), is ignored with a warning. Each entry of
`root_folders` carries its policy too: `read_only`, `allow_rename`, `min_free_bytes`, `min_free_percent`;
one left out keeps the stored value.

A `transcode` block carries the master switch, the lane limits, the originals policy, each library's row (keyed
`media_type/name`) and every saved setup (keyed by its target's `media_type/name`, the document as in the API). A library
or target the importing instance lacks is skipped; a setup that does not validate refuses the whole block before anything is written.

`name_lists` carries every [alias and block list](../reference/block-lists.md) with its address or path and whether it is
on; `alias_entries` and `block_entries` carry the entries typed here, never what a list brought. An address is written
without its user name, password and key-like parameters; an import keeps the stored address of a list it already has, and
a new list with such an address needs the key added. An import adds and updates lists by name, removes none.

The Backups page downloads the document and restores one (2026-09-24).

## Restoring a whole backup

A backup bundle (`solarr-backup.<when>.tar.zst`) holds the settings, jobs, library and statistics databases,
`config.yml` and a manifest (the build, each database's schema and checksum). **Download the newest** as it is, with
the encryption key, or **without the key**: then restoring on another install means entering passwords and keys again.

**Restore a backup** uploads a bundle in pieces and checks it before anything changes: the checksums, an integrity
check of every database, and that every migration it records is one this build can open (a newer build's, or another
development build's, is refused). It shows what would be replaced and whether stored
passwords will be readable. Confirming backs up the current databases and schedules the swap for the **next start**;
restart Solarr to finish. The replaced files are moved to `replaced-<when>/` beside the databases and never deleted by
Solarr. After the swap searching waits until the libraries have been scanned again, as after any recovery. If the
backup was made with another key and carries it, that key is written into `config.yml`, unless
`SOLARR_ENCRYPTION_KEY` sets it.

The same card says afterwards when the restore ran and where the replaced databases are. A swap cut short is finished at
the next start. If a staged file was damaged in between and some databases are already replaced, Solarr refuses to start
and names the folder to move back.

A further kind of a library's own type (a section) is keyed `<media_type>/<name>/<kind>`. A further media type of a library carries `library_of: <media_type>/<name>` of the library it belongs to; import
links it again. A category's `naming` block is present only once the library's naming has been saved; absent,
the library uses its media type's default. On import it is checked by the media type's own
naming scheme (every slot, every token), the same check a save through the interface gets.

A category also carries `type_defaults` (what works added to it start with), `metadata_sources` (its own provider order),
`music_videos` and `include_bootleg_only`. What a library inherits is not written, so an import does not turn it into its own.
Media types of one library may share a root folder; two different libraries may not. A media type an import adds to a library is
open to the accounts that may see the library, and to nobody else.

A proxy's password is never exported. One written into a document by hand is sealed on import; without one the stored password
is kept only while the proxy's address and user stay the same.

## Stable output

Ordering is by natural key, not by id, so exporting twice produces an identical file and a diff
shows only what changed. An export that reshuffles itself is unusable in version control, which
is most of the point.

## All or nothing

An import is arbitrary input — a hand-edited file, an export from a newer version, something
from a forum post. It is validated whole and every problem is reported at once; reporting one
error at a time turns a five-mistake file into five round trips.

Nothing is written unless all of it is valid. A partial import leaves settings in a state the
user never chose and cannot easily undo (architecture section 14.4).

A key the format does not have is the one exception: it is not a problem but a **warning**. What
is known is applied, and the response lists every unknown key with its path and the nearest
valid one (answered 2026-09-24). Silence was the worst option -- a `root_folders:` nested under a
category once imported with a 204 and attached nothing.

`schedules` holds each scheduler task's *changed* cadences, enabled flag and run-at-startup, by
task key; a task absent keeps its defaults, and a field absent keeps what is stored. It exports
what was changed rather than every task because `settings.db` does not know which tasks exist.
`import_extra_files` and `extra_file_extensions` are in the category's `file_management`; absent keeps them.
A category's `file_management` is present only once saved; absent keeps Sonarr's defaults.
The backup retention (`backup_retention`, `backup_keep_count`, `backup_keep_days`) is in
`settings`; absent `backup_retention` leaves all three alone.

## Merge, not replace

Applying a document twice changes nothing the second time — it is how a configuration is kept in
sync. Replacing would mean deleting categories that hold a library to satisfy a file.

## Error framing

`config.Problems` describes both a bad `config.yml` at startup and a bad imported document.
Those are not the same event, so `Problems.Report` takes the caller's own heading and closing
line — telling someone importing through the web interface that "config.yml has 4 errors" and
that "nothing has been started" names a file they did not touch and a process already running.

## Webhooks and definition files

The document also carries `webhooks`, `incoming_webhooks` and `provider_definitions` (the text of each file in a `custom/` folder).
Never an address, a secret, a token or a token hash: those stay on the instance. Libraries are written as `media_type/name`,
a connection as its name.

An import adds and updates by name and deletes nothing. A webhook the instance does not have yet arrives switched off (an
outgoing one has no address, an incoming one a token nobody saw: rotate it); one naming a library or connection that does not
exist is switched off too. An imported definition file is written to `custom/` and still needs its approval in Settings > Provider definitions.
