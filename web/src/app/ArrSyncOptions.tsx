import { addArrFolders } from "@/lib/arrFolders";
import { t, type MessageKey } from "@/lib/i18n";
import { useWhenChanged } from "@/lib/useWhenChanged";
import { useEffect, useRef, useState } from "react";
import { useMutation, useQuery } from "@tanstack/react-query";
import { Plus, X } from "lucide-react";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { useLibraries } from "@/lib/resources";
import { useLibraryLabel } from "@/lib/libraryLabel";

import { ArrImportPreviewPanel, type ProfileChoice } from "./ArrImportPreview";

type ArrInstance = components["schemas"]["ArrInstance"];
type ArrImportRun = components["schemas"]["ArrImportRun"];
type Preview = components["schemas"]["ArrImportPreview"];
type Rewrite = { from: string; to: string };

const input = "rounded-md border border-border-subtle bg-canvas px-2 py-1 text-xs";
const button = "rounded-md border border-border-subtle px-2 py-1 text-xs text-ink-muted hover:text-ink disabled:opacity-50";

// Each app's library type, what it monitors, and an example of its root folder.
const APP_WORDS: Partial<Record<ArrInstance["app"], { mediaType: string; also?: readonly string[]; monitored: MessageKey; path: string }>> = {
  lidarr: { mediaType: "music", monitored: "arrSyncOptions.monitored.lidarr", path: "/music" },
  sonarr: { mediaType: "tv", monitored: "arrSyncOptions.monitored.sonarr", path: "/tv" },
  radarr: { mediaType: "movie", monitored: "arrSyncOptions.monitored.radarr", path: "/movies" },
  readarr: { mediaType: "book", also: ["audiobook"], monitored: "arrSyncOptions.monitored.readarr", path: "/books" },
  chaptarr: { mediaType: "book", also: ["audiobook"], monitored: "arrSyncOptions.monitored.chaptarr", path: "/books" },
  whisparr: { mediaType: "adult", monitored: "arrSyncOptions.monitored.whisparr", path: "/porn" },
  kapowarr: { mediaType: "comic", monitored: "arrSyncOptions.monitored.kapowarr", path: "/comics" },
  mylar3: { mediaType: "comic", monitored: "arrSyncOptions.monitored.mylar3", path: "/comics" },
  comicarr: { mediaType: "comic", monitored: "arrSyncOptions.monitored.comicarr", path: "/comics" },
};

/** What one *Arr import brings in (asked 2026-09-30): its library's folders, monitored and unmonitored
 *  items, which albums, and how its paths read here. */
export function ArrSyncOptions({
  instance,
  onStarted,
  onCancel,
  cancelLabel = "Cancel",
}: {
  instance: ArrInstance;
  onStarted: (run: ArrImportRun) => void;
  onCancel: () => void;
  cancelLabel?: string;
}) {
  const libraryLabel = useLibraryLabel();
  const words = APP_WORDS[instance.app] ?? APP_WORDS.lidarr!;
  const comicManager = instance.app === "kapowarr" || instance.app === "mylar3" || instance.app === "comicarr";
  const [monitoringOnly, setMonitoringOnly] = useState(false);
  const [indexers, setIndexers] = useState(true);
  const [downloadClients, setDownloadClients] = useState(true);
  const [importLists, setImportLists] = useState(true);
  const [limit, setLimit] = useState("");
  const [monitored, setMonitored] = useState(true);
  const [unmonitored, setUnmonitored] = useState(false);
  const [albums, setAlbums] = useState<"all" | "missing" | "complete">("all");
  const [rewrites, setRewrites] = useState<Rewrite[]>([]);
  const [importFolders, setImportFolders] = useState(false);
  const general = useQuery({ queryKey: ["general-settings"], queryFn: () => ok(api.GET("/settings/general")) });
  const [readOnlyChoice, setReadOnlyChoice] = useState<boolean>();
  const readOnlyRoots = readOnlyChoice ?? general.data?.solarr_mode === "arr_companion";
  // Until the mode is known, adding folders could make writable ones beside a running *Arr.
  const readOnlyUnknown = !monitoringOnly && importFolders && readOnlyChoice === undefined && general.data === undefined;
  const [libraryId, setLibraryId] = useState<number | undefined>(instance.category_id ?? undefined);
  const [notes, setNotes] = useState<string[]>([]);
  const [preview, setPreview] = useState<Preview | null>(null);
  const [profiles, setProfiles] = useState<ProfileChoice>({});
  const [settingsInto, setSettingsInto] = useState<number[]>([]);
  const [namingInto, setNamingInto] = useState<number[]>([]);
  const [filtersInto, setFiltersInto] = useState<number[]>([]);
  // A preview answers the options it was asked with; any change asks again.
  useWhenChanged([monitored, unmonitored, albums, rewrites, importFolders, libraryId, monitoringOnly], () => setPreview(null));
  // The running album count, stopped when its options change or the form closes.
  const counted = useRef<AbortController>(null);
  useEffect(() => () => counted.current?.abort(), [monitored, unmonitored, albums, rewrites, importFolders, libraryId, monitoringOnly]);

  const libraries = useLibraries();
  const folders = useQuery({
    queryKey: ["arr-rootfolders", instance.id],
    queryFn: () => ok(api.GET("/arr/instances/{id}/rootfolders", { params: { path: { id: instance.id } } })),
  });
  const rewrite = (path: string) => {
    for (const { from, to } of rewrites) {
      const prefix = from.replace(/\/+$/, "");
      if (prefix && (path === prefix || path.startsWith(`${prefix}/`))) return to.replace(/\/+$/, "") + path.slice(prefix.length);
    }
    return path;
  };

  // What the run brings in: the items (or only their monitoring), and the *Arr's indexers and download clients.
  const options = () => ({
    mode: monitoringOnly ? ("monitoring" as const) : ("add" as const),
    monitored: monitoringOnly ? true : monitored,
    unmonitored: monitoringOnly ? false : unmonitored,
    albums,
    limit: Number(limit) || 0,
    indexers,
    download_clients: downloadClients,
    import_lists: importLists,
    path_rewrites: rewrites.filter((entry) => entry.from.trim() && entry.to.trim()),
  });
  // A preview counts the items an add would bring; with none to add there is nothing to count.
  const addsItems = !monitoringOnly && (monitored || unmonitored);
  const nothingChosen = !monitoringOnly && !monitored && !unmonitored && !indexers && !downloadClients && !importLists;
  const ask = (albumsLater: boolean, signal?: AbortSignal) =>
    ok(api.POST("/arr/instances/{id}/preview", {
      params: { path: { id: instance.id } },
      body: { ...options(), new_folders_library_id: importFolders ? libraryId : undefined, albums_later: albumsLater },
      signal,
    }));
  const counting = useMutation({
    meta: { handlesErrors: true },
    mutationFn: (signal: AbortSignal) => ask(false, signal),
    // The choices made meanwhile stay; only the numbers change.
    onSuccess: (data, signal) => {
      if (!signal.aborted) setPreview(data);
    },
  });
  const progress = useQuery({
    queryKey: ["arr-preview-progress", instance.id],
    queryFn: () => ok(api.GET("/arr/instances/{id}/preview/progress", { params: { path: { id: instance.id } } })),
    enabled: counting.isPending && preview?.parts_pending === true,
    refetchInterval: 2000,
    gcTime: 0,
  });
  const previewing = useMutation({
    meta: { handlesErrors: true },
    mutationFn: () => ask(true),
    onSuccess: (data) => {
      setProfiles(Object.fromEntries(data.profiles.map((profile) => [profile.arr_profile_id, profile.proposed_profile_id ?? null])));
      setSettingsInto(data.settings.filter((library) => library.changes.length > 0).map((library) => library.library_id));
      setPreview(data);
      setNamingInto(data.settings.filter((library) => (library.naming_changes ?? []).length > 0).map((library) => library.library_id));
      setFiltersInto(data.settings.filter((library) => (library.filters ?? []).some((filter) => filter.missing.length === 0)).map((library) => library.library_id));
      if (data.parts_pending) {
        counted.current?.abort();
        counted.current = new AbortController();
        counting.mutate(counted.current.signal);
      }
    },
  });

  const start = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async () => {
      // The library's folders first, so the import below finds each artist's library by them.
      const problems = !monitoringOnly && importFolders && libraryId !== undefined
        ? await addArrFolders((folders.data ?? []).map((folder) => rewrite(folder.path)), libraryId, readOnlyRoots)
        : [];
      const data = await ok(api.POST("/arr/instances/{id}/sync", {
        params: { path: { id: instance.id } },
        body: {
          ...options(),
          new_folders_library_id: libraryId,
          profile_map: Object.entries(profiles).map(([arr, profile]) => ({ arr_profile_id: Number(arr), profile_id: profile })),
          settings_into: settingsInto,
          naming_into: namingInto,
          filters_into: filtersInto,
        },
      }));
      if (!monitoringOnly && importFolders) await api.POST("/schedules/{key}/run", { params: { path: { key: "scan" } } });
      setNotes(problems);
      return data;
    },
    onSuccess: onStarted,
  });

  const appLibraries = (libraries.data ?? []).filter((library) => library.media_type === words.mediaType || words.also?.includes(library.media_type) === true);
  return (
    <section className="flex flex-col gap-2 rounded-md border border-border-subtle bg-canvas p-3 text-xs">
      <h3 className="font-medium text-ink">{t("arrSyncOptions.importFromInstance", { instance: instance.name })}</h3>
      <fieldset className="flex flex-col gap-1">
        <legend className="mb-1 text-ink-muted">{t("arrSyncOptions.whatToBringIn")}</legend>
        <label className="flex items-center gap-1.5">
          <input type="radio" name={`arr-mode-${instance.id}`} checked={!monitoringOnly} onChange={() => setMonitoringOnly(false)} />
          <span title={t("arrSyncOptions.bringInWhatTheArrHolds")}>{t("arrSyncOptions.itemsAndSettings")}</span>
        </label>
        <label className="flex items-center gap-1.5">
          <input type="radio" name={`arr-mode-${instance.id}`} checked={monitoringOnly} onChange={() => setMonitoringOnly(true)} />
          <span title={t("arrSyncOptions.addNothingItemsAlreadyHereAre")}>{t("arrSyncOptions.monitoringOnly")}</span>
        </label>
        {!comicManager && (<>
        <label className="flex items-center gap-1.5">
          <input type="checkbox" checked={indexers} onChange={(event) => setIndexers(event.target.checked)} />
          <span title={t("arrSyncOptions.copyItsNewznabAnd")}>{t("providerDefs.tab.indexer")}</span>
        </label>
        <label className="flex items-center gap-1.5">
          <input type="checkbox" checked={downloadClients} onChange={(event) => setDownloadClients(event.target.checked)} />
          <span title={t("arrSyncOptions.copyItsDownloadClientsTheyArrive")}>{t("providerDefs.tab.download")}</span>
        </label>
        <label className="flex items-center gap-1.5">
          <input type="checkbox" checked={importLists} onChange={(event) => setImportLists(event.target.checked)} />
          <span title={t("arrSyncOptions.importListsHelp")}>{t("arrSyncOptions.importLists")}</span>
        </label>
        </>)}
      </fieldset>
      {!monitoringOnly && (
        <>
      <label className="flex items-center gap-2">
        <input type="checkbox" checked={importFolders} onChange={(event) => setImportFolders(event.target.checked)} />
        <span title={t("arrSyncOptions.addTheArrsRootFoldersTo")}>{t("mediaServers.librariesTitle")}</span>
        <select
          aria-label={t("arrSyncOptions.intoWhichLibrary")}
          value={libraryId ?? ""}
          disabled={!importFolders}
          onChange={(event) => setLibraryId(event.target.value ? Number(event.target.value) : undefined)}
          className={input}
        >
          <option value="">{t("arrSyncOptions.chooseALibrary")}</option>
          {appLibraries.map((library) => (
            <option key={library.id} value={library.id}>
              {libraryLabel(library)}
            </option>
          ))}
        </select>
        {t("arrSyncOptions.andScanThem")}
      </label>
      {importFolders && (folders.data ?? []).length > 0 && (
        <p className="pl-6 font-mono text-ink-muted">{(folders.data ?? []).map((folder) => rewrite(folder.path)).join(" · ")}</p>
      )}
      {importFolders && (
        <label className="flex items-center gap-1.5 pl-6">
          <input type="checkbox" checked={readOnlyRoots} onChange={(event) => setReadOnlyChoice(event.target.checked)} />
          {t("arrSyncOptions.startReadOnly")}
        </label>
      )}
      <label className="flex items-center gap-2">
        {t("arrSyncOptions.tryFirst")}
        <input type="number" min={0} aria-label={t("arrSyncOptions.howManyItemsTo")} placeholder={t("arrSyncOptions.all")} value={limit}
          onChange={(event) => setLimit(event.target.value)} className={`${input} w-16`} />
        {t("arrSyncOptions.itemsOnly")}
      </label>
      <div className="flex flex-col gap-1">
        <span className="text-ink-muted">
          {t("arrSyncOptions.itsPathsReadHereAs", { instance: instance.name, path: words.path, path2: words.path })}
        </span>
        {rewrites.map((entry, index) => (
          <div key={index} className="flex items-center gap-1">
            <input className={input} placeholder={words.path} value={entry.from}
              onChange={(event) => setRewrites(rewrites.map((old, i) => (i === index ? { ...old, from: event.target.value } : old)))} />
            <span className="text-ink-muted">→</span>
            <input className={input} placeholder={`/mnt/media${words.path}`} value={entry.to}
              onChange={(event) => setRewrites(rewrites.map((old, i) => (i === index ? { ...old, to: event.target.value } : old)))} />
            <button type="button" aria-label={t("arrSyncOptions.removeThisPath")} onClick={() => setRewrites(rewrites.filter((_, i) => i !== index))} className={button}>
              <X aria-hidden className="size-3" />
            </button>
          </div>
        ))}
        <button type="button" onClick={() => setRewrites([...rewrites, { from: "", to: "" }])} className={`${button} flex w-fit items-center gap-1`}>
          <Plus aria-hidden className="size-3" /> {t("arrConnectionTools.addAPath")}
        </button>
      </div>
      <div className="flex flex-wrap items-center gap-3">
        <label className="flex items-center gap-1.5">
          <input type="checkbox" checked={monitored} onChange={(event) => setMonitored(event.target.checked)} />
          <span title={`${t(words.monitored)}. ${t("arrSyncOptions.monitoredAsIntent")}`}>{t("franchise.monitored")}</span>
        </label>
        <label className="flex items-center gap-1.5">
          <input type="checkbox" checked={unmonitored} onChange={(event) => setUnmonitored(event.target.checked)} />
          <span title={t("arrSyncOptions.alsoBringInWhatTheArr")}>{t("workIndex.status.unmonitored")}</span>
        </label>
        {instance.app === "lidarr" && (
        <label className="flex items-center gap-1.5">
          {t("releaseTypes.Album")}
          <select value={albums} onChange={(event) => setAlbums(event.target.value as typeof albums)} className={input}>
            <option value="all">{t("arrSyncOptions.all2")}</option>
            <option value="missing">{t("arrConnectionTools.missingTracksInLidarr")}</option>
            <option value="complete">{t("arrConnectionTools.completeInLidarr")}</option>
          </select>
        </label>
        )}
      </div>
        </>
      )}
      {preview && (
        <ArrImportPreviewPanel
          preview={preview}
          appName={instance.name}
          mediaType={words.mediaType}
          profiles={profiles}
          onProfiles={setProfiles}
          settingsInto={settingsInto}
          onSettingsInto={setSettingsInto}
          namingInto={namingInto}
          onNamingInto={setNamingInto}
          filtersInto={filtersInto}
          onFiltersInto={setFiltersInto}
        />
      )}
      {preview?.parts_pending && (
        <p role="status" className={counting.isError ? "text-danger" : "text-ink-muted"}>
          {counting.isError
            ? ((counting.error as { detail?: string }).detail ?? t("arrSyncOptions.couldNotBeRead", { name: instance.name }))
            : t("arrSyncOptions.countingParts", { part_kind: preview.part_kind, read: progress.data?.listed ?? 0, total: preview.parts_expected })}
        </p>
      )}
      <div className="flex items-center gap-2">
        {preview || !addsItems ? (
          <button
            type="button"
            disabled={start.isPending || nothingChosen || readOnlyUnknown}
            onClick={() => start.mutate()}
            className="rounded-md bg-accent-fill px-3 py-1 text-xs text-accent-ink disabled:opacity-50"
          >
            {start.isPending ? t("renamePlanner.starting") : t("files.tab.import")}
          </button>
        ) : (
          <button
            type="button"
            disabled={!addsItems || (importFolders && (libraryId === undefined || folders.isPending)) || previewing.isPending}
            onClick={() => previewing.mutate()}
            className="rounded-md bg-accent-fill px-3 py-1 text-xs text-accent-ink disabled:opacity-50"
          >
            {previewing.isPending ? t("arrSyncOptions.reading", { name: instance.name }) : t("libraryFiles.preview")}
          </button>
        )}
        <button type="button" onClick={onCancel} className={button}>
          {cancelLabel}
        </button>
        {start.isError && <span className="text-danger">{(start.error as { detail?: string }).detail ?? t("setup.task.importRefused")}</span>}
        {previewing.isError && (
          <span className="text-danger">{(previewing.error as { detail?: string }).detail ?? t("arrSyncOptions.couldNotBeRead", { name: instance.name })}</span>
        )}
      </div>
      {notes.map((note) => (
        <p key={note} className="text-warn">{note}</p>
      ))}
    </section>
  );
}
