# Nodes

Work on library files is handed out as **errands**, to the instance itself or to worker nodes approved under
Settings > Nodes.

## Errands and groups

| Group | Errands |
|---|---|
| scan | library sweeps, directory rescans, the tag reads of a scan |
| probe | tag and stream reads, decode and level checks, file hashes, subtitle timing, comic page facts |
| pictures | video hashes and previews, pictures embedded in files |
| fingerprint | audio fingerprints |
| transcode | conversions, up to the checked result |
| files | tag writes, the copy step of a move, audio packet hashes |

The encoder's CRF read (64 KiB of a file's head) is read where it is: handing it out costs more than reading it.

Only files under a root folder become errands. Downloads, staging and temporary files are read where they are. Replacing
a file, the recycle bin, deletions and every database write stay on the instance.

## How it is built

- `internal/nodes`: the errand, `Assign` (which node takes what) and the broker.
- `internal/nodes/runner`: one call type per operation; files are named by root folder and relative path. Its registry
  lists every kind with its wire form: the request is the call as JSON, the answer what `Run` filled in, errors keep
  what they are, and a call that answers as it goes (a sweep, a conversion's ladder) sends parts.
- `internal/nodes/delegate`: the adapter behind the interfaces jobs already take (media tool, scan walker, copy step,
  subtitle timing, conversion).

The built-in node has every root folder and no limit of its own: job pools, lanes and disk rules bound it as before. A
sweep takes no slot, so the reads it waits for can run beside it. Without a node for a group a job waits or is asked
again, and records nothing about the file.

## Protocol and liveness

A node only connects outwards, with an API key of purpose `node`: it registers, then long-polls `POST /node/poll` for
errands and sends progress, parts and results under the errand's token (`internal/nodes/hub`). A new node does nothing
until an administrator approves it; it then does scanning, probing, pictures and fingerprints, one at a time.

| Without contact for | Effect |
|---|---|
| the unreachable wait (45 s) | no new work; what it runs is kept |
| the offline wait (180 s) | its work goes to another node, and a late result is refused |

After a restart of the instance, work a node still holds is taken over by the job that asks for it again (within 120 s)
instead of being done twice. A node sees only the files of errands assigned to it.
