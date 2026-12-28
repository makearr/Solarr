# Webhooks

## Outgoing

Connections > Webhooks (administrators, advanced tier): add a webhook with a name, a preset, the receiver's address, an optional secret, the events and the libraries (none
selected is every library). The address and the secret are sealed at rest and never returned; the list shows the address's host.

Events: `grabbed`, `imported`, `upgraded`, `import_failed`, `download_failed`, `renamed`, `file_recycled`, `work_added`,
`work_removed`, `request_created`, `request_approved`, `health_raised`, `health_cleared`, `test`. `imported`, `upgraded` and
`file_recycled` are recorded where the media servers are told of a placed, changed or recycled file; `grabbed` where the
download history records a grab; `download_failed` and `import_failed` when a download becomes FAILED (an import that found
nothing usable is `import_failed`); `renamed` when a rename job finishes; `work_added` and `work_removed` at the add and
remove actions of the API; `request_created` when a request waits for a decision and `request_approved` when one is approved;
`health_raised` and `health_cleared` when the set of System health checks changes (looked at every five minutes, only while a
webhook takes them, the first look only learns). Health events belong to no library, so the library filter does not hold them back.
An adult library's events reach only a webhook with *include adult libraries*; file paths are in the payload only with
*include file paths*.

Each event goes into an outbox; a task sends due rows every minute (10 s timeout, the receiver's host only; a redirect is never followed, to the same host or another). A 2xx removes the row; any other answer waits 1 minute, 5 minutes, 30 minutes, 2, 6, 12 and 24 hours; the eighth
failure drops the row. A 410 switches the webhook off at once. A receiver that does not answer at all is asked once a run; its other
events wait as if they had been tried. A stored error never holds the address, which can carry a token. The job is refused in a read-only or observing instance.

Headers: `X-Solarr-Event`, `X-Solarr-Delivery` (the outbox row id) and, with a secret, `X-Solarr-Signature: sha256=<hex>`, the
HMAC-SHA256 of the body. Verify in shell:

```sh
printf '%s' "$BODY" | openssl dgst -sha256 -hmac "$SECRET" | sed 's/^.* /sha256=/'
```

Payload `schema: 1`: `schema`, `event`, `at`, `delivery`, `instance{name, version}`, `library{id, name, media_type, kind}`,
`work{id, title, year, ids}`, `parts`, `release`, `files`, `previous_files`, `message`, `quality_profile{id, name}`. Fields are only ever added.
`quality_profile` is present on grab, download, import and upgrade events whose release or file fits a quality profile.

Presets (Settings > Provider definitions, Webhook presets): `generic` (the payload), `discord`, `slack`, `ntfy`, `gotify`, `apprise`. A
preset is a method, headers, a content type and a body template; `json` quotes a value so a title with quotes cannot break
the body.

API: `/api/v1/webhooks` (list, add), `/webhooks/{id}` (replace, delete), `/webhooks/{id}/test`, `/webhooks/events`.

## Rules

Connections > Rules (administrators, advanced tier). A rule names one event, optional conditions (library, media type, tag, reason, quality profile)
and one webhook. It sends what the webhook does not already subscribe to; the webhook's own limits still apply (switched off, library
list, adult libraries, tag limits). A webhook may subscribe to nothing and be used by rules alone. A webhook a rule sends to cannot
be deleted. A rule whose library or tag has been deleted or merged away is marked in the list as never matching; rules
follow a library that is merged into another.

- **Bounds**: at most 50 rules; each sends at most 30 messages an hour. There is no script action.
- **No loops**: a rule only queues a delivery, and a delivery records no event. A receiver that calls an incoming webhook back can
  cause new events; the hourly limit ends that.
- **History**: per rule, the last 100 events it judged, each with *sent* or why not. **Dry run**: judges an unsaved rule against the
  last 20 events of that kind and sends nothing. The kept events hold titles and ids, never paths or addresses.
- **Quality profile**: grab, download, import and upgrade events only. It is the profile of the library's list that the
  release (at a grab) fits, that is, is in its first tiers. An import of a download is judged again on what the probe
  measures of its largest file; where nothing can be measured (books) the grab's judgement stands. Imports Solarr did
  not download, and manual commits of held files, are not judged, and a rule that asks for a profile records that. A
  library with only a target quality has no profile to name. A file made lossless from a lossy one is not detected here.
- **Reason**: a failure's blocklist reason (`DOWNLOAD_FAILED`, `STALLED`, ...) or a health check's id.
- Rules travel on the same outbox and delivery job as webhooks, so dry-run mode holds them back the same way. They are part of a
  backup, not of the configuration export.

API: `/api/v1/rules` (list, add), `/rules/{id}` (replace, delete), `/rules/{id}/runs`, `/rules/preview`.

## Incoming

Connections > Webhooks > Incoming makes a token for another tool. The token (32 random bytes, base64url) is shown once; only its
SHA-256 is stored and it is compared in constant time. Rotate it (`New token`) to cut off the old one.

`POST /api/v1/hooks/{id}` with `Authorization: Bearer <token>` or `X-Solarr-Token: <token>`; `?token=` works for a sender that
cannot set a header (request paths are logged without the query). An unknown id, a wrong token and a disabled hook all answer
the same 404. Sixty calls a minute per hook (429 with `Retry-After`), bodies up to 64 KiB. The body is a JSON object with
`action` (or `?action=`; implied when the token may do one thing) and the fields of the action; fields it does not know are
ignored, so a media server's own payload passes. An action the token was not given answers 403. Every action only enqueues the
job its button enqueues and answers `202 {"job_id": 12, "duplicate": false}` (`job_id` is 0 where the work's own module queues
the job, as for a refresh).

| Action | Body | Does | New token |
|---|---|---|---|
| `scan` | `library_id`, or `path` inside one of the token's library folders | the library or folder scan | on |
| `import` | `path` of a folder inside a download folder (never the download folder itself) | the import of that folder, as a watched folder is | on |
| `refresh` | `work_id`, or `provider` and `id` | the work's metadata refresh | on |
| `playback` | anything | reads the watch state of the token's media server now | on |
| `search` | `work_id` or `library_id` | starts the hunt | off, with a warning |

Paths are resolved (symlinks included) and must lie inside the allowed folder. Import refuses a mode that leaves libraries
alone; search refuses a mode that does not search. Admin API: `/api/v1/incoming-webhooks` (list, add, replace, delete) and
`/incoming-webhooks/{id}/token` (rotate).
