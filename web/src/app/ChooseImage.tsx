import * as Dialog from "@radix-ui/react-dialog";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { X } from "lucide-react";
import { useState } from "react";
import { t } from "@/lib/i18n";

import { api } from "@/api/client";
import { useIsAdministrator } from "@/lib/useAdministrator";

import { remoteImage } from "@/lib/remoteImage";
import { RemoteImg } from "@/ui/RemoteImg";

import { bumpArtwork } from "./artworkVersion";
import { CoverArt } from "./CoverArt";
import { CropImage } from "./CropImage";
import { cropAspect, tileShape, type ImageKind } from "./imageKinds";

type Subject = "works" | "people" | "organisations";

interface ChooseImageProps {
  subject: Subject;
  id: number;
  title: string;
  /** A poster type's pictures come from the CDNs the image cache serves; a cover's are shown as the provider lists them. */
  shape?: "cover" | "poster";
  onChosen?: () => void;
}

/** The shape a subject's picture is shown in, width over height: decided by the subject, never by the caller. */
export function subjectAspect(subject: Subject, shape: "cover" | "poster"): number {
  if (subject === "people") return 1;
  return shape === "poster" ? 2 / 3 : 1;
}

/** Browse the pictures the providers hold for a work or an artist and keep one (M1g 1.3). */
export function ChooseImage(props: ChooseImageProps) {
  const [open, setOpen] = useState(false);
  if (!useIsAdministrator()) return null;
  return (
    <>
      <button
        type="button"
        onClick={() => setOpen(true)}
        className="rounded-md border border-border-subtle px-2 py-1 text-xs text-ink-muted hover:text-ink"
      >
        {t("chooseImage.open")}
      </button>
      {open && <ImagePicker {...props} onClose={() => setOpen(false)} />}
    </>
  );
}

function ImagePicker({ subject, id, title, shape = "cover", onChosen, onClose }: ChooseImageProps & { onClose: () => void }) {
  const queryClient = useQueryClient();
  const options = useQuery({
    queryKey: [subject, id, "artwork-options"],
    queryFn: async () => {
      const path = { params: { path: { id } } };
      const { data, error } =
        subject === "works"
          ? await api.GET("/works/{id}/artwork/options", path)
          : subject === "people"
            ? await api.GET("/people/{id}/artwork/options", path)
            : await api.GET("/organisations/{id}/artwork/options", path);
      if (error) throw error;
      return data;
    },
    staleTime: 5 * 60_000,
    retry: false,
  });
  const choose = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async (url: string) => {
      const request = { params: { path: { id } }, body: { url } };
      const { error } =
        subject === "works"
          ? await api.PUT("/works/{id}/artwork", request)
          : subject === "people"
            ? await api.PUT("/people/{id}/artwork", request)
            : await api.PUT("/organisations/{id}/artwork", request);
      if (error) throw error;
    },
    onSuccess: () => {
      bumpArtwork(subject, id);
      // Whatever page shows this subject's picture asks again, whichever caller opened the picker.
      void queryClient.invalidateQueries();
      onChosen?.();
      onClose();
    },
  });

  const [cropping, setCropping] = useState<{ url: string; label: string; aspect: number; current: boolean } | null>(null);
  // A person is shown in a circle, so square; a poster type's cover is a poster; any other cover is square.
  const aspect = subjectAspect(subject, shape);
  const list = options.data?.options ?? [];
  // A person is always the same square circle whatever a provider calls the picture.
  const kindOf = (kind: string | undefined) => (subject === "people" ? undefined : (kind as ImageKind | undefined));
  return (
    <Dialog.Root open onOpenChange={(next) => !next && onClose()}>
      <Dialog.Portal>
        <Dialog.Overlay className="fixed inset-0 z-40 bg-black/40" />
        <Dialog.Content
          className="fixed top-1/2 left-1/2 z-50 flex max-h-[85vh] w-[min(56rem,calc(100vw-2rem))]
                     -translate-x-1/2 -translate-y-1/2 flex-col gap-3 rounded-lg border border-border-subtle
                     bg-canvas p-4 shadow-xl"
        >
          <div className="flex items-center gap-2">
            <Dialog.Title className="text-sm font-medium">{t("chooseImage.chooseAnImageTitle", { title })}</Dialog.Title>
            <Dialog.Close aria-label={t("action.close")} className="ml-auto rounded-md p-1 text-ink-muted hover:text-ink">
              <X aria-hidden className="size-4" />
            </Dialog.Close>
          </div>
          <Dialog.Description className="text-xs text-ink-muted">
            {t("chooseImage.whatTheMetadataProviders")}
          </Dialog.Description>
          {options.isLoading && <p className="text-sm text-ink-muted">{t("chooseImage.askingTheProviders")}</p>}
          {options.error !== null && options.data && (
            <p className="text-sm text-danger">{t("chooseImage.theProvidersCouldNot")}</p>
          )}
          {options.data && list.length === 0 && (
            <p className="text-sm text-ink-muted">{t("chooseImage.noProviderHasA")}</p>
          )}
          {choose.error !== null && (
            <p className="text-sm text-danger">{t("chooseImage.thatImageCouldNot")}</p>
          )}
          <ul className="grid grid-cols-2 gap-3 overflow-y-auto sm:grid-cols-3 md:grid-cols-4">
            <li>
              {/* The picture in use is always listed, so a picture that no provider offers (embedded, uploaded) is still visible here. */}
              <div className="flex w-full flex-col gap-1 rounded-md border border-accent p-1.5 text-left">
                {subject === "organisations" ? (
                  options.data?.current_url ? (
                    <RemoteImg address={options.data.current_url} size="small" className="aspect-[3/2] w-full rounded bg-white/90 object-contain p-2" />
                  ) : null
                ) : (
                  <CoverArt
                    subject={subject}
                    workId={id}
                    title={title}
                    size="small"
                    fallbackUrl={options.data?.current_url || undefined}
                    className={`w-full object-cover ${subject === "people" ? "aspect-square rounded-full" : shape === "poster" ? "aspect-[2/3] rounded" : "aspect-square rounded"}`}
                  />
                )}
                <span className="text-xs">{t("chooseImage.current")}</span>
                {subject !== "organisations" && options.data?.current_url && (
                  <button
                    type="button"
                    onClick={() => setCropping({ url: options.data?.current_url ?? "", label: t("chooseImage.current"), aspect, current: true })}
                    className="rounded-md border border-border-subtle px-2 py-0.5 text-xs text-ink-muted hover:text-ink"
                  >
                    {t("crop.button")}
                  </button>
                )}
              </div>
            </li>
            {list.map((option) => (
              <li key={option.url}>
                <button
                  type="button"
                  disabled={choose.isPending}
                  onClick={() => choose.mutate(option.url)}
                  className="flex w-full flex-col gap-1 rounded-md border border-border-subtle p-1.5 text-left
                             hover:border-accent disabled:opacity-50"
                >
                  <img
                    src={shape === "poster" || subject === "organisations" ? remoteImage(option.thumb_url, "small") : option.thumb_url}
                    alt={option.label}
                    loading="lazy"
                    referrerPolicy="no-referrer"
                    className={`w-full rounded ${subject === "organisations" ? "aspect-[3/2] bg-white/90 object-contain p-2" : tileShape(kindOf(option.kind), aspect)}`}
                  />
                  <span className="text-xs">{option.label}</span>
                  <span className="text-xs text-ink-muted">{option.source}</span>
                </button>
                {cropAspect(kindOf(option.kind), aspect) !== null && (
                  <button
                    type="button"
                    onClick={() => setCropping({ url: option.url, label: option.label, aspect: cropAspect(kindOf(option.kind), aspect) ?? aspect, current: false })}
                    className="mt-1 w-full rounded-md border border-border-subtle px-2 py-0.5 text-xs text-ink-muted hover:text-ink"
                  >
                    {t("crop.button")}
                  </button>
                )}
              </li>
            ))}
          </ul>
        </Dialog.Content>
      </Dialog.Portal>
      {cropping && (
        <CropImage
          url={cropping.url}
          aspect={cropping.aspect}
          round={subject === "people" && cropping.aspect === 1}
          subject={cropping.current ? { type: subject === "works" ? "work" : "person", id } : undefined}
          title={cropping.label || title}
          onClose={() => setCropping(null)}
          onSaved={() => bumpArtwork(subject, id)}
        />
      )}
    </Dialog.Root>
  );
}
