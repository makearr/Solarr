/** Which track each file is: a file's path to its track's key. */
export type Assignments = Readonly<Record<string, string>>;

export const trackKey = (track: { disc: number; track: number }) => `${track.disc}:${track.track}`;

export function assignmentsOf(files: readonly { rel_path: string; disc: number; track: number }[]): Assignments {
  return Object.fromEntries(files.filter((file) => file.track > 0 || file.disc > 0).map((file) => [file.rel_path, trackKey(file)]));
}

/** The file takes the track, "" for none; the file that had it swaps to this one's old track, else is left unpaired. */
export function assign(current: Assignments, path: string, key: string): Assignments {
  const next: Record<string, string> = { ...current };
  const before = next[path];
  delete next[path];
  if (key === "") return next;
  const holder = Object.keys(next).find((other) => next[other] === key);
  if (holder !== undefined) {
    if (before === undefined) delete next[holder];
    else next[holder] = before;
  }
  next[path] = key;
  return next;
}

export function pairsOf(assigned: Assignments): { rel_path: string; disc: number; track: number }[] {
  return Object.entries(assigned).map(([path, key]) => {
    const [disc, track] = key.split(":").map(Number);
    return { rel_path: path, disc: disc ?? 0, track: track ?? 0 };
  });
}

// Pressings of one recording differ by a few seconds; past this it is likely another take or another song.
const LENGTH_SLACK_MS = 10_000;

export function lengthsDiffer(file: number, track: number): boolean {
  return file > 0 && track > 0 && Math.abs(file - track) > LENGTH_SLACK_MS;
}
