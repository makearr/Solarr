# Nodes

Work on library files is handed out as **errands**. Today the only node is the instance itself; machines of their own
are not part of this build yet.

## Errands and groups

| Group | Errands |
|---|---|
| scan | library sweeps, directory rescans, the tag reads of a scan |
| probe | tag and stream reads, decode and level checks, file hashes, subtitle timing |
| pictures | video hashes and previews, pictures embedded in files |
| fingerprint | audio fingerprints |
| transcode | conversions, up to the checked result |
| files | tag writes, the copy step of a move, audio packet hashes |

Only files under a root folder become errands. Downloads, staging and temporary files are read where they are. Replacing
a file, the recycle bin, deletions and every database write stay on the instance.

## How it is built

- `internal/nodes`: the errand, `Assign` (which node takes what) and the broker.
- `internal/nodes/runner`: one call type per operation; files are named by root folder and relative path.
- `internal/nodes/delegate`: the adapter behind the interfaces jobs already take (media tool, scan walker, copy step,
  subtitle timing, conversion).

The built-in node has every root folder and no limit of its own: job pools, lanes and disk rules bound it as before. A
sweep takes no slot, so the reads it waits for can run beside it. Without a node for a group a job waits or is asked
again, and records nothing about the file.
