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
