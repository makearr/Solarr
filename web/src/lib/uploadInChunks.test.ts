import { expect, it } from "vitest";

import { CHUNK_BYTES, uploadInChunks } from "./uploadInChunks";

it("sends every piece at its offset and stops at the first refusal with the server's words", async () => {
  const file = new Blob([new Uint8Array(CHUNK_BYTES * 2 + 3)]);
  const sent: [number, number][] = [];
  await uploadInChunks(file, async (offset, chunk) => (sent.push([offset, chunk.size]), new Response()), () => {});
  expect(sent).toEqual([[0, CHUNK_BYTES], [CHUNK_BYTES, CHUNK_BYTES], [CHUNK_BYTES * 2, 3]]);
  let calls = 0;
  const refused = uploadInChunks(file, async () => (calls++, new Response(JSON.stringify({ detail: "a restore waits" }), { status: 409 })), () => {});
  await expect(refused).rejects.toThrow("a restore waits");
  expect(calls).toBe(1);
});
