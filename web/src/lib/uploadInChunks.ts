/** Small enough to pass the server's write timeout on a slow line. */
export const CHUNK_BYTES = 4 * 1024 * 1024;

/** Sends a file piece by piece, telling the fraction done; the first refusal stops it with the server's words. */
export async function uploadInChunks(
  file: Blob,
  send: (offset: number, chunk: Blob) => Promise<Response>,
  progress: (fraction: number) => void,
): Promise<void> {
  if (file.size === 0) throw new Error("the file is empty");
  for (let offset = 0; offset < file.size; offset += CHUNK_BYTES) {
    progress(offset / file.size);
    const response = await send(offset, file.slice(offset, offset + CHUNK_BYTES));
    if (!response.ok) {
      const problem = (await response.json().catch(() => undefined)) as { detail?: string } | undefined;
      throw new Error(problem?.detail ?? `upload answered ${response.status}`);
    }
  }
  progress(1);
}
