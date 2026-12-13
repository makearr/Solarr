import * as RadixDialog from "@radix-ui/react-dialog";
import { ExternalLink, X } from "lucide-react";
import { useState, type ReactNode } from "react";

import { t } from "@/lib/i18n";

/** The picture at the size its provider serves it, over the page; a click, Esc or the close button puts it away. */
function Lightbox({ src, title, onClose }: { src: string; title: string; onClose: () => void }) {
  // The first failure is often a provider that was busy; one more try, at a changed address so the browser asks again.
  const [attempt, setAttempt] = useState(0);
  const [failed, setFailed] = useState(false);
  const shown = attempt === 0 ? src : `${src}${src.includes("?") ? "&" : "?"}retry=${attempt}`;
  return (
    <RadixDialog.Root open onOpenChange={(open) => !open && onClose()}>
      <RadixDialog.Portal>
        <RadixDialog.Overlay className="fixed inset-0 z-50 bg-black/85" />
        <RadixDialog.Content
          aria-describedby={undefined}
          onClick={onClose}
          className="fixed inset-0 z-50 flex cursor-zoom-out items-center justify-center p-4 outline-none"
        >
          <RadixDialog.Title className="sr-only">{title}</RadixDialog.Title>
          {failed ? (
            <p className="rounded-md bg-canvas px-4 py-3 text-sm text-ink-muted">{t("lightbox.failed")}</p>
          ) : (
            <img src={shown} alt={title} onError={() => (attempt === 0 ? setAttempt(1) : setFailed(true))} className="max-h-[92vh] max-w-[96vw] object-contain" />
          )}
          <a
            href={src}
            target="_blank"
            rel="noreferrer"
            onClick={(event) => event.stopPropagation()}
            className="fixed bottom-4 left-1/2 flex -translate-x-1/2 items-center gap-1 rounded-md bg-canvas px-3 py-1.5 text-xs text-ink hover:underline"
          >
            <ExternalLink aria-hidden className="size-3.5" />
            {t("lightbox.openOriginal")}
          </a>
          <RadixDialog.Close aria-label={t("lightbox.close")} className="fixed top-4 right-4 rounded-md bg-canvas p-2 text-ink-muted hover:text-ink">
            <X aria-hidden className="size-4" />
          </RadixDialog.Close>
        </RadixDialog.Content>
      </RadixDialog.Portal>
    </RadixDialog.Root>
  );
}

/** Makes the picture inside a click away from its full size: original is the address of the unresized picture. */
export function Zoomable({ original, title, className, children }: { original: string; title: string; className?: string; children: ReactNode }) {
  const [open, setOpen] = useState(false);
  return (
    <>
      <button type="button" aria-label={t("lightbox.view", { title })} onClick={() => setOpen(true)} className={`cursor-zoom-in ${className ?? ""}`}>
        {children}
      </button>
      {open && <Lightbox src={original} title={title} onClose={() => setOpen(false)} />}
    </>
  );
}
