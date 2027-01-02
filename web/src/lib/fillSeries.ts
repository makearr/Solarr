export interface SeriesPoint {
  readonly at: number;
  readonly value: number;
}

/** Spacing of the buckets the server keeps: a point a minute up to two days, a point an hour beyond. */
export function bucketSeconds(spanSeconds: number): number {
  return spanSeconds <= 2 * 86400 ? 60 : 3600;
}

/** Every bucket of [start, end] holds its measured value, or zero where nothing was measured: a period without data is
 *  drawn as nothing happening, never as a straight line between its neighbours. */
export function fillSeries(points: readonly SeriesPoint[], start: number, end: number, step: number): SeriesPoint[] {
  const measured = new Map<number, number>();
  for (const point of points) measured.set(Math.round(point.at / step), point.value);
  const filled: SeriesPoint[] = [];
  for (let bucket = Math.ceil(start / step); bucket * step <= end; bucket++) {
    filled.push({ at: bucket * step, value: measured.get(bucket) ?? 0 });
  }
  return filled;
}

/** Every bucket from the first measurement to `end`, each without one repeating the last: a size that was not read has not changed. */
export function holdSeries(points: readonly SeriesPoint[], end: number, step: number): SeriesPoint[] {
  const measured = new Map(points.map((point) => [Math.round(point.at / step), point.value]));
  const held: SeriesPoint[] = [];
  let value = 0;
  for (let bucket = Math.min(...measured.keys()); bucket * step <= end; bucket++) {
    value = measured.get(bucket) ?? value;
    held.push({ at: bucket * step, value });
  }
  return held;
}

/** Several series as one, bucket by bucket. */
export function sumSeries(parts: readonly (readonly SeriesPoint[])[], step: number): SeriesPoint[] {
  const sums = new Map<number, number>();
  for (const part of parts) {
    for (const point of part) sums.set(Math.round(point.at / step), (sums.get(Math.round(point.at / step)) ?? 0) + point.value);
  }
  return [...sums].sort(([a], [b]) => a - b).map(([bucket, value]) => ({ at: bucket * step, value }));
}
