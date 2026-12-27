import { underBase } from "@/lib/base";
import * as Dialog from "@radix-ui/react-dialog";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { X } from "lucide-react";
import { useRef, useState } from "react";

import { api, ok } from "@/api/client";
import { t } from "@/lib/i18n";
import { refreshImageVersions } from "@/lib/imageVersions";
import { problemText } from "@/lib/useNotifications";

/** The part of the picture to keep, as fractions of its width and height from the top left corner. */
export interface Crop {
  x: number;
  y: number;
  width: number;
  height: number;
}

const MIN_SHARE = 0.1;

/** The largest box of the aspect that fits the picture, centred; the picture's aspect is its width over its height. */
export function centredCrop(aspect: number, pictureAspect: number): Crop {
  const width = Math.min(1, aspect / pictureAspect);
  const height = Math.min(1, pictureAspect / aspect);
  return { x: (1 - width) / 2, y: (1 - height) / 2, width, height };
}

/** A saved box refitted to the aspect: the largest box of it inside the saved one, same centre (a crop saved under another shape). */
export function fittedCrop(saved: Crop, aspect: number, pictureAspect: number): Crop {
  const heightPerWidth = pictureAspect / aspect;
  const width = Math.min(saved.width, saved.height / heightPerWidth);
  const height = width * heightPerWidth;
  return { x: saved.x + (saved.width - width) / 2, y: saved.y + (saved.height - height) / 2, width, height };
}

/** The box moved by a drag, kept inside the picture. */
export function movedCrop(start: Crop, dx: number, dy: number): Crop {
  return { ...start, x: Math.min(1 - start.width, Math.max(0, start.x + dx)), y: Math.min(1 - start.height, Math.max(0, start.y + dy)) };
}

/** The box resized from one corner (the opposite corner stays put) to the pointer, locked to the aspect and kept inside the picture. */
export function resizedCrop(anchorX: number, anchorY: number, pointerX: number, pointerY: number, aspect: number, pictureAspect: number): Crop {
  const directionX = pointerX >= anchorX ? 1 : -1;
  const directionY = pointerY >= anchorY ? 1 : -1;
  // A share of the height is worth pictureAspect / aspect shares of the width.
  const heightPerWidth = pictureAspect / aspect;
  const roomX = directionX > 0 ? 1 - anchorX : anchorX;
  const roomY = directionY > 0 ? 1 - anchorY : anchorY;
  const widest = Math.min(roomX, roomY / heightPerWidth);
  const width = Math.max(MIN_SHARE, Math.min(widest, Math.abs(pointerX - anchorX), Math.abs(pointerY - anchorY) / heightPerWidth));
  const height = width * heightPerWidth;
  return { x: directionX > 0 ? anchorX : anchorX - width, y: directionY > 0 ? anchorY : anchorY - height, width, height };
}

type Drag = { kind: "move"; startX: number; startY: number; box: Crop } | { kind: "resize"; anchorX: number; anchorY: number };

/** Choose the part of a picture to keep, in a box locked to the target aspect; saved per picture and applied where its sizes are made. */
export function CropImage({ url, aspect, round = false, subject, title, onClose, onSaved }: { url: string; aspect: number; round?: boolean; subject?: { type: "work" | "person"; id: number }; title: string; onClose: () => void; onSaved?: () => void }) {
  const queryClient = useQueryClient();
  const saved = useQuery({
    queryKey: ["image-crop", url],
    queryFn: () => ok(api.GET("/images/crop", { params: { query: { url } } })),
    retry: false,
  });
  const [pictureAspect, setPictureAspect] = useState(0);
  const [chosen, setChosen] = useState<Crop | null>(null);
  const [drag, setDrag] = useState<Drag | null>(null);
  const frame = useRef<HTMLDivElement>(null);

  const box: Crop | null = chosen ?? (pictureAspect > 0 ? (saved.data?.crop ? fittedCrop(saved.data.crop, aspect, pictureAspect) : centredCrop(aspect, pictureAspect)) : null);
  const finish = async () => {
    // The new versions first, then every query that holds a picture's address renders it again.
    await refreshImageVersions(queryClient);
    void queryClient.invalidateQueries();
    onSaved?.();
    onClose();
  };
  const save = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async () => {
      if (box) await ok(api.PUT("/images/crop", { body: { url, crop: box, subject_type: subject?.type, subject_id: subject?.id } }));
    },
    onSuccess: finish,
  });
  const remove = useMutation({
    meta: { handlesErrors: true },
    mutationFn: () => ok(api.DELETE("/images/crop", { params: { query: { url, subject_type: subject?.type, subject_id: subject?.id } } })),
    onSuccess: finish,
  });

  const point = (event: React.PointerEvent) => {
    const rect = frame.current?.getBoundingClientRect();
    if (!rect || rect.width === 0 || rect.height === 0) return { x: 0, y: 0 };
    return { x: (event.clientX - rect.left) / rect.width, y: (event.clientY - rect.top) / rect.height };
  };
  const onMove = (event: React.PointerEvent) => {
    if (!drag || !box) return;
    const at = point(event);
    if (drag.kind === "move") setChosen(movedCrop(drag.box, at.x - drag.startX, at.y - drag.startY));
    else setChosen(resizedCrop(drag.anchorX, drag.anchorY, at.x, at.y, aspect, pictureAspect));
  };
  const corner = (name: "nw" | "ne" | "sw" | "se") => {
    if (!box) return null;
    const east = name.endsWith("e");
    const south = name.startsWith("s");
    return (
      <span
        key={name}
        data-testid={`crop-handle-${name}`}
        onPointerDown={(event) => {
          event.stopPropagation();
          (event.currentTarget as HTMLElement).setPointerCapture(event.pointerId);
          setDrag({ kind: "resize", anchorX: east ? box.x : box.x + box.width, anchorY: south ? box.y : box.y + box.height });
        }}
        className="absolute size-4 rounded-full border-2 border-white bg-accent"
        style={{ left: `${east ? 100 : 0}%`, top: `${south ? 100 : 0}%`, transform: "translate(-50%, -50%)", cursor: `${name}-resize`, touchAction: "none" }}
      />
    );
  };

  return (
    <Dialog.Root open onOpenChange={(next) => !next && onClose()}>
      <Dialog.Portal>
        <Dialog.Overlay className="fixed inset-0 z-[60] bg-black/50" />
        <Dialog.Content className="fixed top-1/2 left-1/2 z-[70] flex max-h-[92vh] w-[min(48rem,calc(100vw-2rem))] -translate-x-1/2 -translate-y-1/2 flex-col gap-3 rounded-lg border border-border-subtle bg-canvas p-4 shadow-xl">
          <div className="flex items-center gap-2">
            <Dialog.Title className="text-sm font-medium">{t("crop.title", { title })}</Dialog.Title>
            <Dialog.Close aria-label={t("crop.close")} className="ml-auto rounded-md p-1 text-ink-muted hover:text-ink">
              <X aria-hidden className="size-4" />
            </Dialog.Close>
          </div>
          <Dialog.Description className="text-xs text-ink-muted">{t("crop.help")}</Dialog.Description>
          <div className="flex min-h-0 justify-center overflow-auto">
            <div ref={frame} className="relative inline-block max-w-full select-none" onPointerMove={onMove} onPointerUp={() => setDrag(null)} onPointerCancel={() => setDrag(null)}>
              <img
                src={underBase(`/api/v1/images/original?url=${encodeURIComponent(url)}`)}
                alt={title}
                draggable={false}
                referrerPolicy="no-referrer"
                className="block max-h-[60vh] max-w-full"
                onLoad={(event) => setPictureAspect(event.currentTarget.naturalWidth / Math.max(1, event.currentTarget.naturalHeight))}
              />
              {box && (
                <div
                  data-testid="crop-box"
                  onPointerDown={(event) => {
                    (event.currentTarget as HTMLElement).setPointerCapture(event.pointerId);
                    const at = point(event);
                    setDrag({ kind: "move", startX: at.x, startY: at.y, box });
                  }}
                  className={`absolute cursor-move border-2 border-white shadow-[0_0_0_9999px_rgba(0,0,0,0.55)] ${round ? "rounded-full" : ""}`}
                  style={{ left: `${box.x * 100}%`, top: `${box.y * 100}%`, width: `${box.width * 100}%`, height: `${box.height * 100}%`, touchAction: "none" }}
                >
                  {(["nw", "ne", "sw", "se"] as const).map(corner)}
                </div>
              )}
            </div>
          </div>
          {(save.isError || remove.isError) && <p className="text-sm text-danger">{problemText(save.error ?? remove.error)}</p>}
          <div className="flex flex-wrap items-center justify-end gap-2 text-sm">
            {saved.data?.crop && (
              <button type="button" disabled={remove.isPending} onClick={() => remove.mutate()} className="mr-auto rounded-md border border-border-subtle px-3 py-1 text-ink-muted hover:text-ink">
                {t("crop.remove")}
              </button>
            )}
            <button type="button" onClick={onClose} className="rounded-md border border-border-subtle px-3 py-1 text-ink-muted hover:text-ink">
              {t("crop.cancel")}
            </button>
            <button type="button" disabled={!box || save.isPending} onClick={() => save.mutate()} className="rounded-md bg-accent-fill px-3 py-1 text-accent-ink disabled:opacity-50">
              {t("crop.save")}
            </button>
          </div>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
