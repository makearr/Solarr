import { ChevronLeft, ChevronRight } from "lucide-react";
import { useEffect, useEffectEvent, useRef, useState } from "react";

import { t } from "@/lib/i18n";
import { Button } from "@/ui/Button";

import { fileUrl, isReaderKey } from "./readerModel";
import { useReadingPosition } from "./useReadingPosition";

type Rendition = import("epubjs").Rendition;

/** epub.js (BSD-2-Clause, loaded only here) paginates the book; the place is the EPUB's own CFI. */
export function EpubReader({ mediaObjectId }: { mediaObjectId: number }) {
  const holder = useRef<HTMLDivElement>(null);
  const rendition = useRef<Rendition | null>(null);
  const { saved, save } = useReadingPosition(mediaObjectId);
  const [failed, setFailed] = useState(false);
  const [ready, setReady] = useState(false);
  // The effect below starts the book once per file, when the saved place has loaded; later saves must not restart it.
  const savedPosition = useEffectEvent(() => saved?.position);
  const relocated = useEffectEvent((cfi: string, progress: number) => save(cfi, progress));
  const savedProgress = useEffectEvent(() => saved?.progress ?? 0);
  const loaded = saved !== undefined;

  const onKey = useEffectEvent((event: KeyboardEvent) => {
    if (!isReaderKey(event)) return;
    if (event.key === "ArrowRight" || event.key === "PageDown") void rendition.current?.next();
    else if (event.key === "ArrowLeft" || event.key === "PageUp") void rendition.current?.prev();
    else return;
    event.preventDefault();
  });

  useEffect(() => {
    if (!loaded || !holder.current) return;
    const target = holder.current;
    let cancelled = false;
    let destroy: (() => void) | undefined;
    void (async () => {
      try {
        const { default: ePub } = await import("epubjs");
        if (cancelled) return;
        const book = ePub(fileUrl(mediaObjectId), { openAs: "epub" });
        const shown = book.renderTo(target, { width: "100%", height: "100%", flow: "paginated", spread: "auto" });
        rendition.current = shown;
        destroy = () => book.destroy();
        shown.on("relocated", (location: { start: { cfi: string } }) => {
          const progress = book.locations.length() > 0 ? book.locations.percentageFromCfi(location.start.cfi) : savedProgress();
          relocated(location.start.cfi, progress);
        });
        // The book is an iframe: keys pressed after a click in it never reach the window.
        shown.on("keydown", (event: KeyboardEvent) => onKey(event));
        await shown.display(savedPosition() || undefined);
        if (cancelled) return;
        setReady(true);
        // Locations give the progress; they take a moment to compute and the reader works without them.
        void book.locations.generate(1600).catch(() => undefined);
      } catch {
        if (!cancelled) setFailed(true);
      }
    })();
    return () => {
      cancelled = true;
      destroy?.();
      rendition.current = null;
    };
  }, [loaded, mediaObjectId]);

  useEffect(() => {
    const listen = (event: KeyboardEvent) => onKey(event);
    window.addEventListener("keydown", listen);
    return () => window.removeEventListener("keydown", listen);
  }, []);

  if (failed) return <p className="p-6 text-sm text-danger">{t("reader.failed")}</p>;
  return (
    <div className="flex h-full flex-col">
      <div className="flex items-center gap-2 border-b border-border-subtle px-3 py-1.5 text-sm">
        <Button variant="icon" title={t("reader.previous")} aria-label={t("reader.previous")} onClick={() => void rendition.current?.prev()}>
          <ChevronLeft aria-hidden className="size-4" />
        </Button>
        <Button variant="icon" title={t("reader.next")} aria-label={t("reader.next")} onClick={() => void rendition.current?.next()}>
          <ChevronRight aria-hidden className="size-4" />
        </Button>
        {!ready && <span className="text-ink-muted">{t("reader.loading")}</span>}
      </div>
      <div ref={holder} className="min-h-0 flex-1 bg-white" />
    </div>
  );
}
