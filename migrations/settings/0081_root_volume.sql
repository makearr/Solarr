-- Root folders with the same volume_id take their free space from one place, such as the datasets of one ZFS pool,
-- whose fs_id differ; NULL until the capacity job has measured the folder.
ALTER TABLE root_folder ADD COLUMN volume_id TEXT;
