import { useState } from "react";
import { Link, useNavigate } from "@tanstack/react-router";
import { useQuery } from "@tanstack/react-query";
import * as Dialog from "@radix-ui/react-dialog";
import { ArrowRight, Ellipsis, X } from "lucide-react";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { albumStatusLabel } from "@/lib/albumStatus";
import { formatBytes } from "@/lib/format";
import { t, vocabularyOf } from "@/lib/i18n";
import { remoteImage } from "@/lib/remoteImage";
import { useQualityProfiles, useRootFolders } from "@/lib/resources";
import { useIsAdministrator } from "@/lib/useAdministrator";
import { useLibrary } from "@/lib/useLibrary";
import { useMediaTypes, type MediaTypeInfo } from "@/lib/useMediaTypes";
import { useBelow } from "@/list/useNarrow";
import { Image } from "@/ui/Image";

import { PANEL_BESIDE, titleFolder } from "./panelSelection";
import { useWorkActions } from "./WorkActions";
import { headerFacts } from "./workFormat";

type Detail = components["schemas"]["WorkDetail"];
type Listed = components["schemas"]["Work"];

/** The selected work beside the grid, or as a sheet on narrower screens; its page holds the rest. */
export function WorkPanel({ workId, categoryId, listed, onClose }: { workId: number; categoryId: string; listed: Listed | undefined; onClose: () => void }) {
  const sheet = useBelow(PANEL_BESIDE);
  const detail = useQuery({ queryKey: ["work", workId], queryFn: () => ok(api.GET("/works/{id}", { params: { path: { id: workId } } })) });
  const info = useMediaTypes().find((entry) => entry.key === detail.data?.media_type);
  const title = detail.data?.title ?? listed?.title ?? "";
  const label = t("workPanel.label", { title });
  const body = detail.data ? (
    <PanelBody key={detail.data.id} work={detail.data} info={info} categoryId={ownCategory(detail.data, categoryId)} listed={listed} onClose={onClose} />
  ) : (
    <p className={`p-4 text-sm ${detail.isError ? "text-danger" : "text-ink-muted"}`}>{detail.isError ? t("work.notFound", vocabularyOf(info)) : t("work.loading")}</p>
  );
  const close = (
    <button type="button" aria-label={t("action.close")} onClick={onClose} className="absolute right-2 top-2 z-10 rounded-md bg-black/50 p-1.5 text-white">
      <X aria-hidden className="size-4" />
    </button>
  );
  if (!sheet) {
    return (
      <aside aria-label={label} className="relative m-3 ml-0 max-h-[calc(100%-1.5rem)] w-[340px] shrink-0 self-start overflow-y-auto rounded-[14px] border border-border-subtle bg-surface">
        {close}
        {body}
      </aside>
    );
  }
  return (
    <Dialog.Root open onOpenChange={(open) => !open && onClose()}>
      <Dialog.Portal>
        <Dialog.Overlay className="fixed inset-0 z-40 bg-black/50" />
        <Dialog.Content data-work-sheet aria-describedby={undefined} className="fixed inset-y-0 right-0 z-40 w-[min(22rem,100vw)] overflow-y-auto border-l border-border-subtle bg-surface">
          <Dialog.Title className="sr-only">{label}</Dialog.Title>
          {close}
          {body}
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}

/** The title's own folder, from where its first files lie. */
function useTitleFolder(work: Detail, root: string | undefined): string | undefined {
  const group = work.groups?.find((entry) => entry.present_count > 0);
  const parts = useQuery({
    queryKey: ["work", work.id, "folder", group?.ref],
    enabled: group !== undefined,
    queryFn: () => ok(api.GET("/works/{id}/parts", { params: { path: { id: work.id }, query: { limit: 20, ...(group?.ref ? { group: group.ref } : {}) } } })),
  });
  const file = work.files?.find((entry) => entry.path)?.path ?? parts.data?.items.find((part) => part.file?.path)?.file?.path;
  return titleFolder(file, root, (work.groups ?? []).some((entry) => entry.ref !== ""));
}

/** The route's library when it holds the work, else the work's first: the All list shows several. */
function ownCategory(work: Detail, categoryId: string): string {
  const held = work.library_ids ?? [];
  return held.includes(Number(categoryId)) || held[0] === undefined ? categoryId : String(held[0]);
}

function PanelBody({ work, info, categoryId, listed, onClose }: { work: Detail; info: MediaTypeInfo | undefined; categoryId: string; listed: Listed | undefined; onClose: () => void }) {
  const navigate = useNavigate();
  const administrator = useIsAdministrator();
  const library = useLibrary(categoryId);
  const words = vocabularyOf(info, library?.kind);
  const [more, setMore] = useState(false);
  const actions = useWorkActions({
    work, info, words, categoryId,
    filledSearch: true,
    interactive: { to: "/library/$categoryId/works/$workId/$tab", params: { categoryId, workId: String(work.id), tab: "search" } },
    onRemoved: () => {
      onClose();
      void navigate({ to: ".", replace: true });
    },
  });
  // Profile and folder are the edit dialog's read, which only an editor may make.
  const editable = work.can_request && (administrator || library?.permission === "manage");
  const edit = useQuery({ queryKey: ["work-edit", work.id], enabled: editable, queryFn: () => ok(api.GET("/works/{id}/edit", { params: { path: { id: work.id } } })) });
  const profiles = useQualityProfiles();
  const roots = useRootFolders();
  const folder = useTitleFolder(work, roots.data?.find((root) => root.id === edit.data?.root_folder_ids?.[0])?.path);
  const profile = edit.data && (profiles.data?.find((entry) => entry.id === edit.data.profile_id)?.name ?? t("workPanel.libraryProfile"));
  const monitored = work.groups?.some((group) => group.monitored) ?? listed?.monitored ?? false;
  const fanart = work.pictures?.fanart;
  const poster = work.pictures?.poster;
  const facts = [...headerFacts(work, info), ...(work.facets?.genre ?? work.genres).slice(0, 3)];
  const rows: [string, string | undefined][] = [
    [t("franchise.monitored"), monitored ? t("searching.yes") : t("searching.no")],
    [t("addDialog.profile"), profile],
    [t("transcode.files.size"), listed?.size_bytes ? formatBytes(listed.size_bytes) : undefined],
    [t("workPanel.folder"), folder],
  ];
  return (
    <div className="flex flex-col gap-3 pb-4">
      {fanart ? (
        <div aria-hidden className="h-36 shrink-0 bg-cover bg-center" style={{ backgroundImage: `url(${remoteImage(fanart, "small")})` }} />
      ) : (
        <div className={`mx-auto mt-4 shrink-0 ${info?.work_image === "poster" ? "w-32" : "w-44"}`}>
          <Image shape={info?.work_image ?? "cover"} title={work.title} src={poster ? remoteImage(poster, "small") : undefined} artwork={poster ? undefined : { subject: "works", id: work.id, size: "full" }} />
        </div>
      )}
      <div className="flex flex-col gap-3 px-4">
        <h2 className="text-lg font-semibold leading-snug">{work.preferred_title ?? work.title}</h2>
        {facts.length > 0 && <p className="text-xs text-ink-muted">{facts.join(" · ")}</p>}
        {listed?.status && <span className="w-fit rounded-full border border-border-subtle px-2 py-0.5 text-xs">{albumStatusLabel(listed.status)}</span>}
        {work.description && <p className="line-clamp-5 text-sm text-ink-muted">{work.description}</p>}
        <div className="flex items-center gap-1.5 whitespace-nowrap text-xs [&_button]:px-2.5">
          {actions.searchAction}
          {actions.editAction}
          {actions.monitorAction}
          <button type="button" aria-expanded={more} aria-label={t("addAnywhere.more")} title={t("addAnywhere.more")} onClick={() => setMore(!more)} className="ml-auto rounded-md border border-border-subtle py-2 text-ink-muted hover:text-ink">
            <Ellipsis aria-hidden className="size-4" />
          </button>
        </div>
        {more && (
          <div className="flex flex-wrap items-center gap-2 text-xs">
            {actions.heartAction}
            {actions.ignoreAction}
            {actions.interactiveAction}
            {actions.refreshAction}
            {actions.restAction}
          </div>
        )}
        {actions.after}
        <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 text-sm">
          {rows.filter((row): row is [string, string] => row[1] !== undefined).map(([name, value]) => (
            <div key={name} className="contents">
              <dt className="text-ink-muted">{name}</dt>
              <dd className="break-all text-right">{value}</dd>
            </div>
          ))}
        </dl>
        <Link data-open-page to="/library/$categoryId/works/$workId" params={{ categoryId, workId: String(work.id) }} className="flex items-center justify-center gap-1.5 rounded-md border border-border-subtle py-2 text-sm hover:border-accent">
          {t("workPanel.openPage")}
          <ArrowRight aria-hidden className="size-4" />
        </Link>
      </div>
    </div>
  );
}
