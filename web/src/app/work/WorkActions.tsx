import { useState } from "react";
import { useNavigate } from "@tanstack/react-router";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Disc3, FilePen, Filter, FolderInput, Layers, Library, ListChecks, ListOrdered, Pencil, RefreshCw, Search, Trash2, Mic } from "lucide-react";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { t, type Vocabulary } from "@/lib/i18n";
import { invalidateWorkLists } from "@/lib/resources";
import { useIsAdministrator } from "@/lib/useAdministrator";
import { useLibrary } from "@/lib/useLibrary";
import type { MediaTypeInfo } from "@/lib/useMediaTypes";
import { usePreference } from "@/lib/usePreference";
import { useUnsearched } from "@/lib/useUnsearched";
import { Button } from "@/ui/Button";
import { ConfirmDialog } from "@/ui/ConfirmDialog";
import { Dialog } from "@/ui/Dialog";
import { Failed } from "@/ui/Failed";
import { HeartButton } from "@/ui/HeartButton";
import { IgnoreHeldButton } from "@/ui/IgnoreButton";
import type { Tab } from "@/ui/Tabs";

import { RenamePlanner } from "../RenamePlanner";
import { AddToCollection } from "./AddToCollection";
import { CoverageDialog } from "./CoverageDialog";
import { EditWork } from "./EditWork";
import { FixMatch } from "./FixMatch";
import { grabNote } from "./grabNote";
import { IdentifyUnverifiedWork } from "./IdentifyUnverifiedWork";
import { LibraryMoveDialog } from "./LibraryMoveDialog";
import { NumberingDialog, useNumberingChoices } from "./NumberingDialog";
import { PinButton } from "./PinButton";
import { ReleaseFiltersDialog } from "./ReleaseFiltersDialog";
import { NarratorsDialog } from "./NarratorsDialog";
import { RetagDialog } from "./RetagDialog";
import { TakeBackMatch } from "./TakeBackMatch";
import { isUnverified } from "./workFormat";
import { runInteractiveKey } from "./WorkSearchTab";

type Work = components["schemas"]["WorkDetail"];

/** A work's actions with their dialogs, shared by its page and the detail panel. */
export function useWorkActions({ work, info, words, categoryId, interactive, onRemoved, filledSearch = false }: {
  work: Work;
  info: MediaTypeInfo | undefined;
  words: Vocabulary;
  categoryId: string | undefined;
  interactive: Tab["link"];
  onRemoved: () => void;
  filledSearch?: boolean;
}) {
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const administrator = useIsAdministrator();
  const changed = () => invalidateWorkLists(queryClient, work.id);
  const unsearched = useUnsearched(info, categoryId);
  const groups = work.groups ?? [];
  const monitored = groups.some((group) => group.monitored);
  const [searchOnMonitor] = usePreference("discover.search_on_add", true);
  const [editing, setEditing] = useState(false);
  const [removing, setRemoving] = useState(false);
  const [renaming, setRenaming] = useState(false);
  const [retagging, setRetagging] = useState(false);
  const [movingLibrary, setMovingLibrary] = useState(false);
  const [collecting, setCollecting] = useState(false);
  const library = useLibrary(categoryId ?? "");
  const [numbering, setNumbering] = useState(false);
  const [filtering, setFiltering] = useState(false);
  const [covering, setCovering] = useState(false);
  const [narrating, setNarrating] = useState(false);
  const numberings = useNumberingChoices(work.id, administrator);
  const [removal, setRemoval] = useState({ deleteFiles: false, exclude: true });
  const [note, setNote] = useState<string>();

  const monitor = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async (next: boolean) => {
      await ok(api.POST("/works/{id}/monitor", { params: { path: { id: work.id } }, body: { monitored: next, search: next && searchOnMonitor } }));
    },
    onSuccess: changed,
  });
  // A series is searched season by season on the server: Sonarr's "Search monitored".
  const search = useMutation({
    mutationFn: async () => {
      const { data, error } = await api.POST("/works/{id}/grab", { params: { path: { id: work.id } } });
      if (error) throw error;
      return grabNote(data);
    },
    onSuccess: (summary) => {
      setNote(summary);
      changed();
    },
    onError: () => setNote(t("search.failed")),
  });
  const askSearch = useMutation({
    mutationFn: () => ok(api.POST("/works/{id}/request-search", { params: { path: { id: work.id } } })),
    onSuccess: () => setNote(t("search.requested")),
    onError: () => setNote(t("search.requestFailed")),
  });
  const refresh = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async () => {
      await ok(api.POST("/works/{id}/refresh", { params: { path: { id: work.id } } }));
    },
    onSuccess: changed,
  });
  const remove = useMutation({
    meta: { handlesErrors: true },
    mutationFn: () => ok(api.POST("/works/{id}/remove", { params: { path: { id: work.id } }, body: { delete_files: removal.deleteFiles, exclude: removal.exclude, cancel_downloads: true } })),
    onSuccess: (result) => {
      setRemoving(false);
      invalidateWorkLists(queryClient, work.id);
      if (result?.work_deleted) onRemoved();
      else changed();
    },
  });

  const heartAction = (
    <>
      <HeartButton subject="work" id={work.id} name={work.title} className="self-center" />
      <PinButton workId={work.id} categoryId={categoryId} elsewhere={work.elsewhere} />
    </>
  );
  const monitorAction = (
    <>
      {!unsearched && (
      <Button
        disabled={!work.can_request}
        busy={monitor.isPending}
        title={work.can_request ? undefined : t("workPage.monitoringNeedsAddAccessTo")}
        icon={<MonitorIcon monitored={monitored} />}
        onClick={() => monitor.mutate(!monitored)}
      >
        {monitored ? t("franchise.monitored") : t("action.monitor")}
      </Button>
      )}
    </>
  );
  const ignoreAction = (
    <>
      {categoryId !== undefined && <IgnoreHeldButton item={{ categoryId: Number(categoryId), subject: "work", id: work.id }} />}
    </>
  );
  const searchAction = (
    <>
      {!unsearched && work.can_request && groups.length > 0 && (
        <Button variant={filledSearch ? "primary" : "secondary"} busy={search.isPending} busyLabel="Searching…" icon={<Search aria-hidden className="size-4" />} onClick={() => search.mutate()}>
          {t("action.search")}
        </Button>
      )}
      {!unsearched && !work.can_request && library?.permission === "request" && groups.length > 0 && (
        <Button variant={filledSearch ? "primary" : "secondary"} busy={askSearch.isPending} icon={<Search aria-hidden className="size-4" />} onClick={() => askSearch.mutate()}>
          {t("action.askSearch")}
        </Button>
      )}
    </>
  );
  const interactiveAction = (
    <>
      {!unsearched && work.can_request && groups.length > 0 && (
        <Button icon={<ListChecks aria-hidden className="size-4" />} onClick={() => {
          queryClient.setQueryData(runInteractiveKey(work.id), true);
          void navigate(interactive);
        }}>
          {t("action.interactive")}
        </Button>
      )}
    </>
  );
  const refreshAction = (
    <>
      {work.can_request && (
        <Button busy={refresh.isPending} icon={<RefreshCw aria-hidden className={`size-4 ${refresh.isPending ? "animate-spin" : ""}`} />} onClick={() => refresh.mutate()}>
          {t("action.refresh")}
        </Button>
      )}
    </>
  );
  const editAction = (
    <>
      {work.can_request && (administrator || library?.permission === "manage") && (
        <Button icon={<Pencil aria-hidden className="size-4" />} onClick={() => setEditing(true)}>
          {t("action.edit")}
        </Button>
      )}
    </>
  );
  const restAction = (
    <>
      {administrator && categoryId !== undefined && library?.levels.some((level) => level.entity === "franchise") && (
        <Button icon={<Layers aria-hidden className="size-4" />} onClick={() => setCollecting(true)}>
          {t("collection.add.button")}
        </Button>
      )}
      {administrator && categoryId !== undefined && (
        <Button icon={<FilePen aria-hidden className="size-4" />} onClick={() => setRenaming(true)}>
          {t("action.renamePreview")}
        </Button>
      )}
      {administrator && info?.retags_releases && (
        <Button icon={<Disc3 aria-hidden className="size-4" />} onClick={() => setRetagging(true)}>
          {t("retag.title")}
        </Button>
      )}
      {administrator && categoryId !== undefined && (
        <Button icon={<FolderInput aria-hidden className="size-4" />} onClick={() => setMovingLibrary(true)}>
          {t("workIndex.moveToLibrary")}
        </Button>
      )}
      {administrator && numberings.data && (
        <Button icon={<ListOrdered aria-hidden className="size-4" />} onClick={() => setNumbering(true)}>
          {t("numbering.title")}
        </Button>
      )}
      {!unsearched && administrator && info?.release_filters && (
        <Button icon={<Filter aria-hidden className="size-4" />} onClick={() => setFiltering(true)}>
          {t("releaseFilters.title")}
        </Button>
      )}
      {!unsearched && administrator && info?.roles.some((role) => role.key === "narrator") && (
        <Button icon={<Mic aria-hidden className="size-4" />} onClick={() => setNarrating(true)}>
          {t("narrators.title")}
        </Button>
      )}
      {administrator && info?.part_coverage && (
        <Button icon={<Library aria-hidden className="size-4" />} onClick={() => setCovering(true)}>
          {t("coverage.action")}
        </Button>
      )}
      {administrator && categoryId !== undefined && isUnverified(work.external_ids) && <IdentifyUnverifiedWork work={work} categoryId={Number(categoryId)} />}
      {administrator && categoryId !== undefined && info?.pairs_held_imports && !isUnverified(work.external_ids) && <FixMatch work={work} categoryId={Number(categoryId)} />}
      {administrator && <TakeBackMatch work={work} />}
      {administrator && (
        <Button variant="danger" icon={<Trash2 aria-hidden className="size-4" />} onClick={() => setRemoving(true)}>
          {t("action.remove")}
        </Button>
      )}
    </>
  );
  const after = (
    <>
      {(note || refresh.isError || monitor.isError) && (
        <p className="text-xs text-ink-muted">{refresh.isError ? t("workPage.refreshFailed") : monitor.isError ? t("downloadFolders.thatCouldNotBe") : note}</p>
      )}
      {editing && <EditWork work={work} info={info} onClose={() => setEditing(false)} />}
      {covering && <CoverageDialog workId={work.id} title={work.title} onClose={() => setCovering(false)} />}
      {filtering && <ReleaseFiltersDialog owner={{ kind: "work", id: work.id }} title={work.title} onClose={() => setFiltering(false)} />}
      {narrating && <NarratorsDialog workId={work.id} title={work.title} onClose={() => setNarrating(false)} />}
      {numbering && <NumberingDialog workId={work.id} title={work.title} onClose={() => setNumbering(false)} />}
      {renaming && categoryId !== undefined && (
        <Dialog title={t("action.renamePreview")} description={work.title} width="wide" onClose={() => setRenaming(false)}>
          <RenamePlanner categoryId={Number(categoryId)} workId={work.id} previewAtOnce />
        </Dialog>
      )}
      {retagging && <RetagDialog workId={work.id} title={work.title} onClose={() => setRetagging(false)} />}
      {movingLibrary && categoryId !== undefined && (
        <LibraryMoveDialog
          subject={{ workId: work.id, title: work.title }}
          mediaType={work.media_type}
          fromLibraryId={Number(categoryId)}
          onClose={() => setMovingLibrary(false)}
          onDone={() => setMovingLibrary(false)}
        />
      )}
      {collecting && categoryId !== undefined && <AddToCollection categoryId={categoryId} workId={work.id} title={work.title} onClose={() => setCollecting(false)} />}
      {removing && (
        <ConfirmDialog
          title={t("work.remove.title", { title: work.title })}
          consequence={t("work.remove.consequence", words)}
          confirmLabel={t("action.remove")}
          danger
          busy={remove.isPending}
          onCancel={() => setRemoving(false)}
          onConfirm={() => remove.mutate()}
        >
          <div className="flex flex-col gap-2 text-sm">
      <label className="flex items-center gap-2">
        <input type="checkbox" checked={removal.deleteFiles} onChange={(event) => setRemoval({ ...removal, deleteFiles: event.target.checked })} />
        {t("work.remove.deleteFiles")}
      </label>
      <label className="flex items-center gap-2">
        <input type="checkbox" checked={removal.exclude} onChange={(event) => setRemoval({ ...removal, exclude: event.target.checked })} />
        {t("workPage.doNotAddItBack")}
      </label>
      {remove.isError && <Failed error={remove.error}>{t("blocklist.thatCouldNotBe")}</Failed>}
          </div>
        </ConfirmDialog>
      )}
    </>
  );
  return { heartAction, monitorAction, ignoreAction, searchAction, interactiveAction, refreshAction, editAction, restAction, after };
}

function MonitorIcon({ monitored }: { monitored: boolean }) {
  return monitored ? <span aria-hidden className="size-2 rounded-full bg-accent" /> : <span aria-hidden className="size-2 rounded-full border border-ink-muted" />;
}
