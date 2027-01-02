-- People, organisations, tags and subscriptions. Column lists follow table order.

-- name: CreatePerson :one
INSERT INTO person (name, sort_name, disambiguation, kind, gender, country,
                    born, died, fields_json, monitored, added_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
RETURNING id, name, sort_name, disambiguation, kind, gender, country, born, died,
          fields_json, monitored, added_at, name_locked, shown_name;

-- name: GetPerson :one
SELECT id, name, sort_name, disambiguation, kind, gender, country, born, died,
       fields_json, monitored, added_at, name_locked, shown_name
FROM person WHERE id = ?;

-- name: SetPersonMonitored :exec
UPDATE person SET monitored = ? WHERE id = ?;

-- Fills in only the person columns still empty, never overwriting one that
-- already holds something -- a backfill for people resolved before a field
-- had a source, not a refresh (a manual override must always win, ADR-8).
-- name: BackfillPersonDetails :exec
UPDATE person SET
  name           = CASE WHEN name_locked = 1 THEN name ELSE COALESCE(NULLIF(CAST(sqlc.arg(name) AS TEXT), ''), name) END,
  sort_name      = CASE WHEN name_locked = 1 THEN sort_name ELSE COALESCE(NULLIF(CAST(sqlc.arg(sort_name) AS TEXT), ''), sort_name) END,
  disambiguation = CASE WHEN COALESCE(disambiguation, '') = '' THEN sqlc.arg(disambiguation) ELSE disambiguation END,
  kind           = CASE WHEN COALESCE(kind, '') = ''           THEN sqlc.arg(kind)           ELSE kind END,
  gender         = CASE WHEN COALESCE(gender, '') = ''         THEN sqlc.arg(gender)         ELSE gender END,
  country        = CASE WHEN COALESCE(country, '') = ''        THEN sqlc.arg(country)        ELSE country END,
  born           = CASE WHEN COALESCE(born, '') = ''           THEN sqlc.arg(born)           ELSE born END,
  died           = CASE WHEN COALESCE(died, '') = ''           THEN sqlc.arg(died)           ELSE died END,
  fields_json    = CASE WHEN COALESCE(fields_json, '') = ''    THEN sqlc.arg(fields_json)    ELSE fields_json END
WHERE id = sqlc.arg(id);

-- name: AddPersonAlias :exec
INSERT INTO person_alias (person_id, alias, normalized, source)
VALUES (?, ?, ?, ?)
ON CONFLICT (person_id, alias) DO UPDATE SET
  normalized = excluded.normalized,
  source = excluded.source;

-- The person detail page's own need: every alias this person is known by.
-- name: ListAliasesForPerson :many
SELECT alias FROM person_alias WHERE person_id = ? ORDER BY alias;

-- A stage name is often the only way to connect a release to a person (ADR-32).
-- name: FindPeopleByAlias :many
SELECT p.id, p.name, p.sort_name, p.disambiguation, p.kind, p.gender, p.country,
       p.born, p.died, p.fields_json, p.monitored, p.added_at
FROM person p
JOIN person_alias a ON a.person_id = p.id
WHERE a.normalized = ? ORDER BY p.sort_name COLLATE NOCASE, p.id;

-- A provider-identified person by this name, ignoring case: an unverified album's folder artist joins them.
-- name: FindIdentifiedPeopleByName :many
SELECT p.id FROM person p
WHERE p.name = sqlc.arg(name) COLLATE NOCASE
  AND EXISTS (SELECT 1 FROM person_external_id x WHERE x.person_id = p.id AND x.provider NOT LIKE 'local:%')
ORDER BY p.id LIMIT 2;

-- The same by a MusicBrainz alias: an artist renamed upstream is still found by its old folder name.
-- name: FindIdentifiedPeopleByAlias :many
SELECT DISTINCT p.id FROM person p
JOIN person_alias a ON a.person_id = p.id
WHERE a.alias = sqlc.arg(name) COLLATE NOCASE
  AND EXISTS (SELECT 1 FROM person_external_id x WHERE x.person_id = p.id AND x.provider NOT LIKE 'local:%')
ORDER BY p.id LIMIT 2;

-- name: LinkPersonExternalID :exec
INSERT INTO person_external_id (provider, external_id, person_id)
VALUES (?, ?, ?)
ON CONFLICT (provider, external_id) DO UPDATE SET person_id = excluded.person_id;

-- A further id of a person: the first person to claim it keeps it, so a key never moves between same-named people.
-- name: AddPersonExternalID :exec
INSERT INTO person_external_id (provider, external_id, person_id)
VALUES (?, ?, ?)
ON CONFLICT (provider, external_id) DO NOTHING;

-- The people that several external ids of one provider name, ids given as a JSON array.
-- name: ListPersonIDsByExternalIDs :many
SELECT external_id, person_id FROM person_external_id
WHERE provider = sqlc.arg(provider) AND external_id IN (SELECT value FROM json_each(sqlc.arg(external_ids)));

-- name: GetPersonByExternalID :one
SELECT p.id, p.name, p.sort_name, p.disambiguation, p.kind, p.gender, p.country,
       p.born, p.died, p.fields_json, p.monitored, p.added_at, p.name_locked, p.shown_name
FROM person p
JOIN person_external_id e ON e.person_id = p.id
WHERE e.provider = ? AND e.external_id = ?;

-- What subscription.expand needs to go from a subscribed person back to the
-- provider id their discography is browsed by.
-- name: ListPersonExternalIDs :many
SELECT provider, external_id, person_id
FROM person_external_id WHERE person_id = ? ORDER BY provider;

-- edition_id and part_id are 0 for a credit on the work itself (Appendix E, D2).
-- name: AddCredit :exec
INSERT INTO credit (person_id, work_id, edition_id, part_id, role, character, ord)
VALUES (?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (person_id, work_id, edition_id, part_id, role, character) DO UPDATE SET
  ord = excluded.ord;

-- The work itself only. A narrator credited on one audiobook edition, or a soloist
-- on one track, is not a credit on the work and must not appear here.
-- name: ListCreditsForWork :many
SELECT person_id, work_id, edition_id, part_id, role, character, ord
FROM credit
WHERE work_id = ? AND edition_id = 0 AND part_id = 0
ORDER BY role, ord, person_id;

-- The work detail page's own need: a credit is not useful to display without
-- the person's name, and a second round-trip per credit is not worth saving
-- a join for.
-- name: ListCreditsForWorkWithPerson :many
SELECT c.person_id, c.role, c.ord, p.name AS person_name, c.character,
       CAST(COALESCE(p.shown_name, '') AS TEXT) AS shown_name,
       CAST(COALESCE(NULLIF(p.disambiguation, ''), p.country, '') AS TEXT) AS disambiguation,
       CAST(COALESCE(json_extract(p.fields_json, '$.image_url'), '') AS TEXT) AS image_url
FROM credit c
JOIN person p ON p.id = c.person_id
WHERE c.work_id = ? AND c.edition_id = 0 AND c.part_id = 0
ORDER BY c.role, c.ord, COALESCE(p.shown_name, p.sort_name) COLLATE NOCASE;

-- The provider ids of the people a work credits, for what names a person by id.
-- name: ListCreditedPersonIDs :many
SELECT e.person_id, e.provider, e.external_id
FROM person_external_id e
WHERE e.person_id IN (SELECT c.person_id FROM credit c WHERE c.work_id = ? AND c.edition_id = 0 AND c.part_id = 0)
ORDER BY e.person_id, e.provider, e.external_id;

-- The credits of a page of parts: an episode's guest stars, director and writers.
-- name: ListCreditsForParts :many
SELECT c.part_id, c.person_id, c.role, c.character, p.name AS person_name,
       CAST(COALESCE(p.shown_name, '') AS TEXT) AS shown_name
FROM credit c
JOIN person p ON p.id = c.person_id
WHERE c.work_id = sqlc.arg(work_id) AND c.part_id IN (sqlc.slice('part_ids'))
ORDER BY c.part_id, c.ord, p.sort_name COLLATE NOCASE, p.id;

-- name: ListCreditsForEdition :many
SELECT person_id, work_id, edition_id, part_id, role, character, ord
FROM credit WHERE edition_id = ? AND edition_id != 0 ORDER BY role, ord, person_id;

-- Per-track performers and composers, which is what classical and various-artists
-- releases need and what a work-level credit cannot express.
-- name: ListCreditsForPart :many
SELECT person_id, work_id, edition_id, part_id, role, character, ord
FROM credit WHERE part_id = ? AND part_id != 0 ORDER BY role, ord, person_id;

-- Every credit anywhere under a work, at any scope. Coverage counts use this;
-- the work-level listing above deliberately does not.
-- name: ListAllCreditsUnderWork :many
SELECT person_id, work_id, edition_id, part_id, role, character, ord
FROM credit WHERE work_id = ? ORDER BY part_id, edition_id, role, ord, person_id;

-- Discography rows, plus availability (wanted state, on-disk), are composed
-- as raw SQL in internal/db/library/people.go instead of here: the scalar
-- subqueries that carry wanted_state/on_disk are correlated per row, which
-- sqlc cannot see is nullable the way it can a real table column -- it would
-- type wanted_state as a plain non-null string and panic the first row with
-- no monitored desired_item. works.go's workStateColumn already established
-- the same raw-SQL-with-manual-Scan shape for exactly this reason.

-- name: CreateOrganisation :one
INSERT INTO organisation (name, sort_name, kind, parent_id, country, fields_json, monitored)
VALUES (?, ?, ?, ?, ?, ?, ?)
RETURNING id, name, sort_name, kind, parent_id, country, fields_json, monitored;

-- name: GetOrganisation :one
SELECT id, name, sort_name, kind, parent_id, country, fields_json, monitored
FROM organisation WHERE id = ?;

-- name: LinkWorkOrganisation :exec
INSERT INTO work_organisation (work_id, organisation_id, role)
VALUES (?, ?, ?)
ON CONFLICT (work_id, organisation_id, role) DO NOTHING;

-- name: ListOrganisationsForWork :many
SELECT work_id, organisation_id, role
FROM work_organisation WHERE work_id = ? ORDER BY role, organisation_id;

-- The organisations a work is made or aired by, named.
-- name: ListNamedOrganisationsForWork :many
SELECT wo.organisation_id, o.name, wo.role
FROM work_organisation wo JOIN organisation o ON o.id = wo.organisation_id
WHERE wo.work_id = ? ORDER BY wo.role, o.name COLLATE NOCASE, o.id;

-- name: CreateTag :one
INSERT INTO tag (name, slug, parent_id, description, source, genre_tree)
VALUES (?, ?, ?, ?, ?, ?)
RETURNING id, name, slug, parent_id, description, source, genre_tree;

-- name: GetTagBySlug :one
SELECT id, name, slug, parent_id, description, source, genre_tree FROM tag WHERE slug = ?;

-- The closure is materialised, so inserting a tag inserts its ancestry too.
-- name: AddTagClosure :exec
INSERT INTO tag_closure (ancestor_id, descendant_id, depth)
SELECT c.ancestor_id AS ancestor_id,
       sqlc.arg(descendant_id) AS descendant_id,
       c.depth + 1 AS depth
FROM tag_closure c WHERE c.descendant_id = sqlc.arg(parent_id);

-- Every tag is its own ancestor at depth zero, so a root tag still matches.
-- name: AddTagSelfClosure :exec
INSERT INTO tag_closure (ancestor_id, descendant_id, depth)
VALUES (?, ?, 0)
ON CONFLICT (ancestor_id, descendant_id) DO NOTHING;

-- name: AssignTag :exec
INSERT INTO tag_assignment (tag_id, subject_type, subject_id, source)
VALUES (?, ?, ?, ?)
ON CONFLICT (tag_id, subject_type, subject_id, source) DO NOTHING;

-- A provider refresh removes only what that provider assigned, never a user's
-- own curation (ADR-33).
-- name: ClearProviderTagAssignments :exec
DELETE FROM tag_assignment
WHERE subject_type = ? AND subject_id = ? AND source = ?;

-- name: ListTagsForSubject :many
SELECT tag_id, subject_type, subject_id, source
FROM tag_assignment WHERE subject_type = ? AND subject_id = ? ORDER BY tag_id, source;

-- The work detail page's own need, same reasoning as ListCreditsForWorkWithPerson.
-- name: ListTagsForSubjectWithName :many
SELECT t.id AS tag_id, t.name AS tag_name
FROM tag_assignment a
JOIN tag t ON t.id = a.tag_id
WHERE a.subject_type = ? AND a.subject_id = ?
ORDER BY t.name, t.id;

-- Genre chips for the artist page (Lidarr-like): the union of every genre
-- tagged on any work credited to this person -- Person itself carries no
-- genre of its own (ADR-32's own fields are biographical, not stylistic).
-- name: ListGenresForPersonDiscography :many
SELECT DISTINCT t.id AS tag_id, t.name AS tag_name
FROM tag_assignment a
JOIN tag t ON t.id = a.tag_id
JOIN credit c ON c.work_id = a.subject_id
WHERE a.subject_type = 'work' AND c.person_id = sqlc.arg(person_id)
ORDER BY t.name;

-- name: CreateSubscription :one
INSERT INTO subscription (subject_type, subject_id, media_types_json, roles_json,
                          category_id, profile_id, filters_json,
                          monitor_back_catalogue, enabled, user_id, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
RETURNING id, subject_type, subject_id, media_types_json, roles_json, category_id,
          profile_id, filters_json, monitor_back_catalogue, enabled, user_id, created_at;

-- name: CountEnabledSubscriptionsWithoutLibrary :one
SELECT CAST(COUNT(*) AS INTEGER) FROM subscription WHERE enabled = 1 AND category_id IS NULL;

-- name: ListEnabledSubscriptions :many
SELECT id, subject_type, subject_id, media_types_json, roles_json, category_id,
       profile_id, filters_json, monitor_back_catalogue, enabled, user_id, created_at
FROM subscription WHERE enabled = 1 ORDER BY id;

-- The sweep's order: never read first, then the longest unread.
-- name: ListEnabledSubscriptionsOldestRead :many
SELECT s.id, s.subject_type, s.subject_id, s.media_types_json, s.roles_json, s.category_id,
       s.profile_id, s.filters_json, s.monitor_back_catalogue, s.enabled, s.user_id, s.created_at
FROM subscription s
LEFT JOIN subscription_read r ON r.subscription_id = s.id
WHERE s.enabled = 1 ORDER BY COALESCE(r.read_at, 0), s.id;

-- name: RecordSubscriptionRead :exec
INSERT INTO subscription_read (subscription_id, read_at) VALUES (?, ?)
ON CONFLICT (subscription_id) DO UPDATE SET read_at = excluded.read_at;

-- One follow per subject, user and library; "IS" matches NULL as the constraint's own NULLs do not.
-- name: GetSubscriptionForSubject :one
SELECT id, subject_type, subject_id, media_types_json, roles_json, category_id,
       profile_id, filters_json, monitor_back_catalogue, enabled, user_id, created_at
FROM subscription WHERE subject_type = ? AND subject_id = ? AND user_id IS ? AND category_id IS ?
ORDER BY id LIMIT 1;

-- name: ListSubscriptionsForSubject :many
SELECT id, subject_type, subject_id, media_types_json, roles_json, category_id,
       profile_id, filters_json, monitor_back_catalogue, enabled, user_id, created_at
FROM subscription WHERE subject_type = ? AND subject_id = ? AND (user_id IS ? OR user_id IS NULL)
ORDER BY category_id, user_id IS NULL, id;

-- name: CountEnabledSubscriptionsForSubject :one
SELECT CAST(COUNT(*) AS INTEGER) AS follows FROM subscription WHERE subject_type = ? AND subject_id = ? AND enabled = 1;

-- When the newest enabled follow of anybody was made; 0: nobody follows.
-- name: NewestEnabledSubscriptionForSubject :one
SELECT CAST(COALESCE(MAX(created_at), 0) AS INTEGER) AS newest FROM subscription WHERE subject_type = ? AND subject_id = ? AND enabled = 1;

-- name: DeleteSubscription :exec
DELETE FROM subscription WHERE id = ?;

-- name: AddRelationship :exec
INSERT INTO relationship (from_type, from_id, to_type, to_id, kind)
VALUES (?, ?, ?, ?, ?)
ON CONFLICT (from_type, from_id, to_type, to_id, kind) DO NOTHING;

-- name: DeletePerson :exec
DELETE FROM person WHERE id = ?;

-- name: RecordPersonRefresh :exec
INSERT INTO person_refresh (person_id, refreshed_at) VALUES (?, ?)
ON CONFLICT (person_id) DO UPDATE SET refreshed_at = excluded.refreshed_at;

-- The monitored artists to refresh next: never refreshed first, then the stalest. One without a MusicBrainz id has
-- nothing to refresh from and would stay first for ever.
-- name: ListArtistsDueRefresh :many
SELECT p.id FROM person p
LEFT JOIN person_refresh r ON r.person_id = p.id
WHERE p.monitored = 1 AND (r.refreshed_at IS NULL OR r.refreshed_at < sqlc.arg(before))
  AND EXISTS (SELECT 1 FROM person_external_id x WHERE x.person_id = p.id AND x.provider = 'musicbrainz:artist')
ORDER BY COALESCE(r.refreshed_at, 0), p.id
LIMIT sqlc.arg(page_size);

-- The people known by one provider and not yet by another, not asked since the time: the readers of that provider can
-- give them the missing id. Never asked first, then the stalest.
-- name: ListPeopleLackingProviderID :many
SELECT p.id FROM person p
JOIN person_external_id known ON known.person_id = p.id AND known.provider = sqlc.arg(has_provider)
LEFT JOIN person_refresh r ON r.person_id = p.id
WHERE (r.refreshed_at IS NULL OR r.refreshed_at < sqlc.arg(before))
  AND NOT EXISTS (SELECT 1 FROM person_external_id missing WHERE missing.person_id = p.id AND missing.provider = sqlc.arg(lacks_provider))
GROUP BY p.id
ORDER BY COALESCE(r.refreshed_at, 0), p.id
LIMIT sqlc.arg(page_size);

-- The monitored artists credited on a wanted album released within the window.
-- name: ListArtistsWithFreshRelease :many
SELECT DISTINCT c.person_id FROM credit c
JOIN person p ON p.id = c.person_id AND p.monitored = 1
JOIN work w ON w.id = c.work_id AND w.media_type = 'music'
JOIN desired_item d ON d.work_id = c.work_id
JOIN hunt_queue h ON h.desired_item_id = d.id
WHERE h.release_date BETWEEN sqlc.arg(released_from) AND sqlc.arg(released_until);

-- name: UpdateSubscriptionScope :exec
UPDATE subscription SET media_types_json = ?, roles_json = ?, category_id = ?, filters_json = ?,
                        monitor_back_catalogue = ?, enabled = 1
WHERE id = ?;

-- name: ListOrganisationExternalIDs :many
SELECT provider, external_id FROM organisation_external_id WHERE organisation_id = ? ORDER BY provider, external_id;

-- name: SetOrganisationMonitored :exec
UPDATE organisation SET monitored = ? WHERE id = ?;

-- A work is listed under the first person credited in the role: a movie's director.
-- name: SetWorkLeadFromRole :exec
UPDATE work SET
  lead_person_id = (SELECT cr.person_id FROM credit cr WHERE cr.work_id = sqlc.arg(work_id) AND cr.part_id = 0 AND cr.edition_id = 0 AND cr.role = sqlc.arg(role)
                    ORDER BY cr.ord, cr.person_id LIMIT 1),
  lead_person_sort_name = (SELECT pe.sort_name FROM credit cr JOIN person pe ON pe.id = cr.person_id
                           WHERE cr.work_id = sqlc.arg(work_id) AND cr.part_id = 0 AND cr.edition_id = 0 AND cr.role = sqlc.arg(role)
                           ORDER BY cr.ord, cr.person_id LIMIT 1)
WHERE work.id = sqlc.arg(work_id)
  AND EXISTS (SELECT 1 FROM credit cr WHERE cr.work_id = sqlc.arg(work_id) AND cr.part_id = 0 AND cr.edition_id = 0 AND cr.role = sqlc.arg(role));

-- name: RenamePersonByHand :exec
UPDATE person SET name = sqlc.arg(name), sort_name = sqlc.arg(name), name_locked = 1, shown_name = NULL WHERE id = sqlc.arg(id);

-- A provider's own spelling replaces the stored one unless a person typed the name.
-- name: RenamePersonFromProvider :exec
UPDATE person SET name = sqlc.arg(name), sort_name = sqlc.arg(name) WHERE id = sqlc.arg(id) AND name_locked = 0;

-- name: SetPersonGender :exec
UPDATE person SET gender = ? WHERE id = ?;

-- Where a bounded sweep over people stopped, kept beside the id marks: the next run continues behind it and wraps.
-- name: GetSweepCursor :one
SELECT value FROM id_high_water WHERE name = ?;

-- name: SetSweepCursor :exec
INSERT INTO id_high_water (name, value) VALUES (?, ?) ON CONFLICT (name) DO UPDATE SET value = excluded.value;

-- name: RefusePersonExternalID :exec
INSERT OR REPLACE INTO person_external_refused (person_id, provider, external_id, forgotten_at) VALUES (?, ?, ?, ?);

-- name: AllowPersonExternalID :execrows
DELETE FROM person_external_refused WHERE person_id = ? AND provider = ? AND external_id = ?;

-- name: DeletePersonExternalID :execrows
DELETE FROM person_external_id WHERE person_id = ? AND provider = ? AND external_id = ?;

-- The forgotten ids of a person, with who holds each now.
-- name: ListForgottenPersonIDs :many
SELECT r.provider, r.external_id, x.person_id AS holder_id, p.name AS holder_name
FROM person_external_refused r
LEFT JOIN person_external_id x ON x.provider = r.provider AND x.external_id = r.external_id
LEFT JOIN person p ON p.id = x.person_id
WHERE r.person_id = ?
ORDER BY r.forgotten_at DESC, r.provider, r.external_id;

-- What stands on a person, shown before one of their ids is forgotten.
-- name: PersonDependents :one
SELECT
  (SELECT COUNT(DISTINCT c.work_id) FROM credit c WHERE c.person_id = sqlc.arg(person_id)) AS works,
  (SELECT COUNT(*) FROM subscription s WHERE s.subject_type = 'person' AND s.subject_id = sqlc.arg(person_id)) AS follows,
  (SELECT COUNT(*) FROM artwork a WHERE a.subject_type = 'person' AND a.subject_id = sqlc.arg(person_id))
    + (SELECT COUNT(*) FROM person i WHERE i.id = sqlc.arg(person_id) AND json_extract(i.fields_json, '$.image_url') <> '') AS pictures;

-- The people one provider keys by a name holding a word, for a merge of two spellings of one writer.
-- name: ListPeopleByKeyWord :many
SELECT p.id, p.name, p.born, p.monitored, p.name_locked,
       CAST((SELECT COUNT(*) FROM credit c WHERE c.person_id = p.id) AS INTEGER) AS credits
FROM person_external_id x
JOIN person p ON p.id = x.person_id
WHERE x.provider = sqlc.arg(provider) AND x.external_id LIKE sqlc.arg(pattern)
GROUP BY p.id ORDER BY p.id;

-- Files a person still filed under their plain name; a music artist keeps MusicBrainz's.
-- name: FileUnfiledPerson :exec
UPDATE person SET sort_name = sqlc.arg(sort_name)
WHERE person.id = sqlc.arg(id) AND sort_name = name
  AND NOT EXISTS (SELECT 1 FROM person_external_id x WHERE x.person_id = person.id AND x.provider = 'musicbrainz:artist');
