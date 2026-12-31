# Nodes

Work on library files is handed out as **errands**, to the instance itself or to worker nodes approved under
Nodes.

<p align="center"><img src="screenshots/nodes.png" alt="Nodes: this instance and a worker with their status, cores, GPU conversions, queues and running work" width="900"></p>

## A paired instance as a node

A paired instance can work for the other one without a second container: switch on **Work for it** on its row under
Connections > Instances, on the machine that is to do the work. It appears under **Nodes** on the other side, is
approved there once and is limited like any node. It needs an instance it can connect to (not one that only connects
here), and the pairing's key must belong to an administrator on the other side. Off by default; disabling or removing the
pairing stops it.

## A node

A node is the same image started with `SOLARR_MODE=node`. It has no database, no web interface and no open port: it
connects out to the instance, asks for work and reports. It needs the instance's address and an API key of purpose
**Worker node** (Users). It appears under **Nodes** and does nothing until approved there.

A node beside the files (for example on the NAS that holds them):

```yaml
services:
  solarr-node:
    image: ghcr.io/makearr/solarr:latest
    restart: unless-stopped
    environment:
      PUID: 1000
      PGID: 1000
      SOLARR_MODE: node
      SOLARR_MASTER_URL: http://solarr:5454
      SOLARR_MASTER_API_KEY_FILE: /run/secrets/solarr_node_key
    volumes:
      - ./node-config:/config
      - /mnt/media:/media
```

A node that mounts the library somewhere else (a GPU server or a laptop on a network share) needs no path settings:
it looks for each root folder at the same path, at every mount and two levels below, by comparing sample files. Name
further places in `SOLARR_NODE_PATHS`, or set the path by hand on the node's page. A copy of the library (a backup, a
mirrored instance) holds the same files, so the instance also writes a fresh file into each root's recycle folder for every
look: only the folder that shows it counts. Where the instance cannot write one (a read-only folder), a folder found by
its files is only read from and shown as not confirmed. A path set by hand is taken at your word, and shown as not
confirmed when the file is not there. Give a GPU node the devices as for
the instance (`container-runtime.md`) and turn on its *Converting* switch, which is off for a new node. Every machine converts with what it has: a file that would take the GPU on one
takes the processor on a node without one, where that node has CPU places. An instance without a GPU uses a node's.

- **Names.** This instance is called *Main* and a node *Worker 1*, *Worker 2* and so on, unless `SOLARR_NODE_NAME` or a
  real host name says more (a container's own id does not). Click a name to rename it; on this
  instance that is also its name towards paired instances (also in Settings > General). The switch on each row turns
  a node off: it gets no new work, and what it runs is finished. The coloured badge says how it stands: online, paused,
  unreachable, offline.
- **Queues.** CPU video, GPU video and audio conversions wait in queues of their own, each with its own limit, so a busy
  processor never holds up the graphics hardware. A node reports its processor cores and how many conversions its
  graphics hardware encodes at once, and its limits follow from that (`reference/transcoding.md`) until you type a
  number; empty the field to follow the hardware again. Without a working hardware encoder the GPU queue has no place.
- **Size.** A node keeps no database and no web page. Waiting for work it takes 10-20 MB of memory and next to no processor time.
- **Writing.** A node writes only where the root folder allows it, and only for the groups *converting* and *moving
  files*, both off for a new node. Turn *moving files* on only where the node reaches the library as reliably as the
  instance does.
- **A share that drops out.** Before and during its work a node checks that the folder still holds the files it was
  recognised by. When it does not, the work goes to another machine, nothing is reported missing, and the folder is
  looked for again.
- **Without the folder.** With *Work on files it does not have* on, the instance sends a file, the node works in its
  temporary folder and sends the result back. It costs a full copy over the network each way.
- **Side by side.** Reading tags, hashing, pictures and fingerprints run on every node's free slots at the same time
  as on the instance, which keeps reading as much as it does alone. A busy disk or the background limits of the
  instance hold back only its own share. A node's *Other work at once* setting is how much of it is given at once; conversions have
  the limits of their queues.
- **Read only.** A root folder marked read only, and every folder while the instance is in read-only, observe or
  safe mode, is never written by a node either.
- **Offline.** A node that loses the instance keeps working for the offline wait; after that its work is given to
  another and it stops. A node that shuts down hands its work back at once.
- **Several instances.** `SOLARR_MASTER_URL` and `SOLARR_MASTER_API_KEY` take comma-separated lists (one key for all,
  or one each). `SOLARR_NODE_MAX_PARALLEL` caps what runs across all of them.
- **Changes.** With scanning on, a node watches the root folders it has found and reports changed folders. When it
  starts watching, it asks for one scan of each, which catches what changed while it was away.
- **Health.** `solarr healthcheck` is healthy while an instance has answered in the last 90 seconds.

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
