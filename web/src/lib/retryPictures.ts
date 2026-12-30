const WAITS_MS = [1_000, 3_000, 8_000, 16_000, 32_000];

/** The server answers at once for a picture still queued at its provider, so it is asked for again here before the
 *  component showing it is told it failed. */
export function retryPictures(target: Window = window): () => void {
  const tries = new WeakMap<HTMLImageElement, { address: string; used: number }>();
  const onError = (event: Event) => {
    const image = event.target;
    if (!(image instanceof HTMLImageElement) || !image.src.includes("/api/v1/images/remote")) return;
    const address = image.src.replace(/&again=\d+$/, "");
    const known = tries.get(image);
    const used = known?.address === address ? known.used : 0;
    const wait = WAITS_MS[used];
    if (wait === undefined) return;
    // Kept from the image's own handler, which would put the fallback in its place for good.
    event.stopPropagation();
    tries.set(image, { address, used: used + 1 });
    target.setTimeout(() => {
      if (image.isConnected && image.src.replace(/&again=\d+$/, "") === address) image.src = `${address}&again=${used + 1}`;
    }, wait);
  };
  target.addEventListener("error", onError, true);
  return () => target.removeEventListener("error", onError, true);
}
