-- Import folders: Best match instead of one library, its own answer to adding unknown items (NULL follows the setting)
-- and what an item it adds is monitored for.
ALTER TABLE download_folder ADD COLUMN best_match INTEGER NOT NULL DEFAULT 0 CHECK (best_match IN (0, 1));
ALTER TABLE download_folder ADD COLUMN add_unknown INTEGER CHECK (add_unknown IN (0, 1));
ALTER TABLE download_folder ADD COLUMN monitor TEXT NOT NULL DEFAULT 'none' CHECK (monitor IN ('none', 'all', 'future', 'library'));

-- A name given to a pairing here; empty shows the name the other instance reports.
ALTER TABLE peer ADD COLUMN local_name TEXT NOT NULL DEFAULT '';

-- Per linked library: send new files to the other side, take what it sends at once, and keep removals made here to itself.
ALTER TABLE peer_library ADD COLUMN send_new INTEGER NOT NULL DEFAULT 0 CHECK (send_new IN (0, 1));
ALTER TABLE peer_library ADD COLUMN accept_new INTEGER NOT NULL DEFAULT 0 CHECK (accept_new IN (0, 1));
ALTER TABLE peer_library ADD COLUMN keep_removals INTEGER NOT NULL DEFAULT 0 CHECK (keep_removals IN (0, 1));

-- Where the exchange of cached metadata answers with a paired instance has come to.
ALTER TABLE peer ADD COLUMN answers_cursor TEXT NOT NULL DEFAULT '';

-- Whether this instance works for the paired one as a worker node.
ALTER TABLE peer ADD COLUMN work_for INTEGER NOT NULL DEFAULT 0 CHECK (work_for IN (0, 1));

-- Whether accounts are taken over with the paired instance; both sides have to say so.
ALTER TABLE peer ADD COLUMN sync_users INTEGER NOT NULL DEFAULT 0 CHECK (sync_users IN (0, 1));

-- What the last user sync saw of one account, so only a change on the other side since then is applied.
CREATE TABLE peer_account (
  peer_id      INTEGER NOT NULL REFERENCES peer(id) ON DELETE CASCADE,
  peer_user_id INTEGER NOT NULL,
  -- NULL once the account was deleted here: it is not made again.
  user_id      INTEGER REFERENCES app_user(id) ON DELETE SET NULL,
  created      INTEGER NOT NULL CHECK (created IN (0, 1)),
  their_hash   TEXT    NOT NULL,
  their_role   TEXT    NOT NULL,
  their_access TEXT    NOT NULL,
  our_hash     TEXT    NOT NULL,
  our_role     TEXT    NOT NULL,
  our_access   TEXT    NOT NULL,
  -- A higher role the other side has, waiting for an administrator here.
  offered_role TEXT    NOT NULL DEFAULT '' CHECK (offered_role IN ('', 'admin', 'user')),
  PRIMARY KEY (peer_id, peer_user_id)
) WITHOUT ROWID;
CREATE INDEX peer_account_by_user ON peer_account(user_id) WHERE user_id IS NOT NULL;

-- Cold storage per linked library: keep only the hot set here, the other side holds everything.
ALTER TABLE peer_library ADD COLUMN cold INTEGER NOT NULL DEFAULT 0 CHECK (cold IN (0, 1));
ALTER TABLE peer_library ADD COLUMN cold_next INTEGER NOT NULL DEFAULT 5 CHECK (cold_next >= 0);
ALTER TABLE peer_library ADD COLUMN cold_new_days INTEGER NOT NULL DEFAULT 30 CHECK (cold_new_days >= 0);
ALTER TABLE peer_library ADD COLUMN cold_watched_days INTEGER NOT NULL DEFAULT 7 CHECK (cold_watched_days >= 0);
ALTER TABLE peer_library ADD COLUMN cold_limit_gb INTEGER NOT NULL DEFAULT 0 CHECK (cold_limit_gb >= 0);
