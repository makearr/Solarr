import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { t, type MessageKey } from "@/lib/i18n";
import { useCategories } from "@/lib/resources";
import { Button } from "@/ui/Button";
import { inputStyle } from "@/ui/form";

type Folder = components["schemas"]["PeerFolder"];
type RemoteLibrary = components["schemas"]["PeerRemoteLibrary"];
type Link = components["schemas"]["PeerLink"];

/** What a new link starts with: nothing moves until the direction says so. */
export const newLink = (categoryId: number): Link => ({
  category_id: categoryId, direction: "pull", files: "none", sync_removals: false, acquire: "either", sync_watch: false,
});

/** The paired instance's folders, and which of its libraries go with which here. */
export function PeerDetail({ peerId, name, watch }: { peerId: number; name: string; watch: boolean }) {
  const queryClient = useQueryClient();
  const key = ["peers", peerId, "detail"];
  const path = { params: { path: { id: peerId } } };
  const detail = useQuery({ queryKey: key, queryFn: () => ok(api.GET("/peers/{id}/detail", path)) });
  const changed = () => void queryClient.invalidateQueries({ queryKey: key });
  const detect = useMutation({
    mutationFn: () => ok(api.POST("/peers/{id}/detect", path)),
    onSuccess: (data) => queryClient.setQueryData(key, data),
  });

  if (detail.isError) return <p className="text-sm text-danger">{t("instances.detail.couldNotRead")}</p>;
  if (!detail.data) return <p className="text-sm text-ink-muted">{t("instances.detail.reading")}</p>;
  return (
    <div className="flex flex-col gap-3 border-t border-border-subtle pt-2">
      <div className="flex items-center gap-2">
        <h4 className="text-sm font-semibold">{t("instances.detail.folders")}</h4>
        <Button className="ml-auto" disabled={detect.isPending} onClick={() => detect.mutate()}>{t("instances.detail.detect")}</Button>
      </div>
      <ul className="flex flex-col gap-2">
        {detail.data.folders.map((folder) => <FolderRow key={folder.root_id} peerId={peerId} folder={folder} onChanged={changed} />)}
      </ul>
      {detail.data.folders.length === 0 && <p className="text-sm text-ink-muted">{t("instances.detail.noFolders")}</p>}
      <h4 className="text-sm font-semibold">{t("instances.detail.libraries")}</h4>
      <ul className="flex flex-col gap-2">
        {detail.data.libraries.map((library) => <LibraryRow key={library.id} peerId={peerId} library={library} onChanged={changed} />)}
      </ul>
      {detail.data.libraries.length === 0 && <p className="text-sm text-ink-muted">{t("instances.detail.noLibraries")}</p>}
      {detail.data.libraries.some((library) => library.links.length > 0) && <SyncNow peerId={peerId} onDone={changed} />}
      {detail.data.libraries.length > 0 && <Migrate peerId={peerId} name={name} libraries={detail.data.libraries} onDone={changed} />}
      {watch && <Accounts peerId={peerId} />}
    </div>
  );
}

function FolderRow({ peerId, folder, onChanged }: { peerId: number; folder: Folder; onChanged: () => void }) {
  const [local, setLocal] = useState(folder.local_path ?? "");
  const params = { params: { path: { id: peerId, root_id: folder.root_id } } };
  const set = useMutation({
    mutationFn: (value: string) => ok(api.PUT("/peers/{id}/folders/{root_id}", { ...params, body: { local_path: value } })),
    onSuccess: onChanged,
  });
  const reset = useMutation({ mutationFn: () => ok(api.DELETE("/peers/{id}/folders/{root_id}", params)), onSuccess: onChanged });
  return (
    <li className="flex flex-wrap items-center gap-2 text-sm">
      <span className="font-mono text-xs">{folder.path}</span>
      <span className="text-xs text-ink-muted">
        {t(`instances.folder.${folder.state}`)} · {t(`instances.folder.${folder.source}`)}
      </span>
      <input
        className={`${inputStyle} min-w-40 flex-1`} value={local} onChange={(event) => setLocal(event.target.value)}
        aria-label={t("instances.folder.local", { path: folder.path })} placeholder={t("instances.folder.localPlaceholder")}
      />
      <Button disabled={set.isPending || !local.trim()} onClick={() => set.mutate(local.trim())}>{t("instances.folder.set")}</Button>
      <Button disabled={set.isPending} onClick={() => { setLocal(""); set.mutate(""); }}>{t("instances.folder.notShared")}</Button>
      {folder.source === "manual" && <Button disabled={reset.isPending} onClick={() => reset.mutate()}>{t("instances.folder.automatic")}</Button>}
    </li>
  );
}

function LibraryRow({ peerId, library, onChanged }: { peerId: number; library: RemoteLibrary; onChanged: () => void }) {
  const categories = useCategories();
  const mine = (categories.data ?? []).filter((category) => !library.media_type || category.media_type === library.media_type);
  const nameOf = (id: number) => categories.data?.find((category) => category.id === id)?.name ?? String(id);
  const [chosen, setChosen] = useState("");
  const save = useMutation({
    mutationFn: (link: Link) =>
      ok(api.PUT("/peers/{id}/libraries/{library_id}", { params: { path: { id: peerId, library_id: library.id } }, body: link })),
    onSuccess: onChanged,
  });
  const unlink = useMutation({
    mutationFn: (categoryId: number) =>
      ok(api.DELETE("/peers/{id}/libraries/{library_id}", { params: { path: { id: peerId, library_id: library.id }, query: { category_id: categoryId } } })),
    onSuccess: onChanged,
  });
  const linked = new Set(library.links.map((link) => link.category_id));

  return (
    <li className="flex flex-col gap-1 rounded-md border border-border-subtle p-2 text-sm">
      <div className="flex flex-wrap items-center gap-2">
        <span className="font-medium">{library.name}</span>
        <span className="text-xs text-ink-muted">{t("instances.library.works", { count: library.work_count })}</span>
      </div>
      {library.links.map((link) => (
        <LinkRow key={link.category_id} name={nameOf(link.category_id)} link={link} busy={save.isPending || unlink.isPending}
          onChange={(next) => save.mutate(next)} onUnlink={() => unlink.mutate(link.category_id)} />
      ))}
      {library.suggestions.filter((one) => !linked.has(one.category_id)).map((suggestion) => (
        <div key={suggestion.category_id} className="flex flex-wrap items-center gap-2">
          <span>{t("instances.library.suggested", { name: nameOf(suggestion.category_id) })}</span>
          <span className="text-xs text-ink-muted">{suggestion.reasons.map((reason) => t(`instances.reason.${reason}`)).join(", ")}</span>
          <Button disabled={save.isPending} onClick={() => save.mutate(newLink(suggestion.category_id))}>{t("instances.library.link")}</Button>
        </div>
      ))}
      <div className="flex flex-wrap items-center gap-2">
        <select className={inputStyle} value={chosen} onChange={(event) => setChosen(event.target.value)} aria-label={t("instances.library.pick", { name: library.name })}>
          <option value="">{t("instances.library.other")}</option>
          {mine.filter((category) => !linked.has(category.id)).map((category) => <option key={category.id} value={category.id}>{category.name}</option>)}
        </select>
        <Button disabled={!chosen || save.isPending} onClick={() => { save.mutate(newLink(Number(chosen))); setChosen(""); }}>{t("instances.library.link")}</Button>
      </div>
      {save.isError && <p className="text-xs text-danger">{t("common.saveFailed")}</p>}
    </li>
  );
}

function LastSync({ counts }: { counts: NonNullable<Link["last_sync"]> }) {
  const skipped = counts.declined + counts.ambiguous + counts.no_ids + counts.failed;
  return (
    <p className="w-full text-xs text-ink-muted">
      {t("instances.sync.last", { when: new Date(counts.at).toLocaleString(), added: counts.added, updated: counts.updated, skipped })}
      {skipped > 0 && " " + t("instances.sync.skipped", { declined: counts.declined, ambiguous: counts.ambiguous, noIds: counts.no_ids, failed: counts.failed })}
      {counts.removed > 0 && " " + t("instances.sync.removed", { removed: counts.removed })}
    </p>
  );
}

function LinkRow({ name, link, busy, onChange, onUnlink }: { name: string; link: Link; busy: boolean; onChange: (link: Link) => void; onUnlink: () => void }) {
  const choice = <K extends "direction" | "files" | "acquire">(field: K, values: readonly Link[K][]) => (
    <label className="flex items-center gap-1 text-xs">
      {t(`instances.link.${field}`)}
      <select className={inputStyle} value={link[field]} disabled={busy} onChange={(event) => onChange({ ...link, [field]: event.target.value })}>
        {values.map((value) => <option key={value} value={value}>{t(`instances.link.${field}.${value}` as MessageKey)}</option>)}
      </select>
    </label>
  );
  return (
    <div className="flex flex-wrap items-center gap-2">
      <span>{t("instances.library.linkedWith", { name })}</span>
      {choice("direction", ["off", "pull", "serve", "both"])}
      {choice("files", ["none", "wanted", "all"])}
      {choice("acquire", ["either", "me", "peer"])}
      {(["sync_removals", "sync_watch"] as const).map((field) => (
        <label key={field} className="flex items-center gap-1 text-xs">
          <input type="checkbox" checked={link[field]} disabled={busy} onChange={(event) => onChange({ ...link, [field]: event.target.checked })} />
          {t(`instances.link.${field}`)}
        </label>
      ))}
      <Button disabled={busy} onClick={onUnlink}>{t("instances.library.unlink")}</Button>
      {link.last_sync && <LastSync counts={link.last_sync} />}
      {!link.last_sync && (link.direction === "pull" || link.direction === "both") && <p className="w-full text-xs text-ink-muted">{t("instances.sync.none")}</p>}
      {link.sync_removals && <p className="w-full text-xs text-ink-muted">{t("instances.link.sync_removals.hint")}</p>}
    </div>
  );
}

function SyncNow({ peerId, onDone }: { peerId: number; onDone: () => void }) {
  const sync = useMutation({
    mutationFn: () => ok(api.POST("/peers/{id}/sync", { params: { path: { id: peerId } } })),
    // The pass runs as a job; its counts are there a moment later.
    onSuccess: () => window.setTimeout(onDone, 3000),
  });
  return (
    <div className="flex items-center gap-2 text-sm">
      <Button disabled={sync.isPending} onClick={() => sync.mutate()}>{t("instances.sync.now")}</Button>
      {sync.isSuccess && <span className="text-ink-muted">{t("instances.sync.started")}</span>}
      {sync.isError && <span className="text-danger">{t("common.saveFailed")}</span>}
    </div>
  );
}

/** Takes everything of chosen libraries over at once: each is linked to pull, with all files. */
function Migrate({ peerId, name, libraries, onDone }: { peerId: number; name: string; libraries: RemoteLibrary[]; onDone: () => void }) {
  const categories = useCategories();
  const [open, setOpen] = useState(false);
  // By their library id: a library here, 0 for a new one, absent to leave it.
  const [chosen, setChosen] = useState<Record<number, number>>({});
  const [settings, setSettings] = useState(false);
  const migrate = useMutation({
    mutationFn: () => ok(api.POST("/peers/{id}/migrate", {
      params: { path: { id: peerId } },
      body: { settings, libraries: Object.entries(chosen).map(([library, category]) => ({ library_id: Number(library), category_id: category })) },
    })),
    onSuccess: () => { onDone(); setChosen({}); },
  });
  const choose = (library: number, value: string) => {
    const next = { ...chosen };
    if (value === "") delete next[library];
    else next[library] = Number(value);
    setChosen(next);
  };
  return (
    <div className="flex flex-col gap-2">
      <div>
        <Button aria-expanded={open} onClick={() => setOpen(!open)}>{t("instances.migrate.open")}</Button>
      </div>
      {open && (
        <fieldset className="flex flex-col gap-2 text-sm">
          <legend className="sr-only">{t("instances.migrate.open")}</legend>
          <p className="text-ink-muted">{t("instances.migrate.explain", { name })}</p>
          {libraries.map((library) => (
            <label key={library.id} className="flex flex-wrap items-center gap-2">
              <span>{library.name}</span>
              <select className={inputStyle} value={chosen[library.id] ?? ""} onChange={(event) => choose(library.id, event.target.value)}>
                <option value="">{t("instances.migrate.leave")}</option>
                <option value="0">{t("instances.migrate.create")}</option>
                {(categories.data ?? []).filter((category) => category.media_type === library.media_type).map((category) => (
                  <option key={category.id} value={category.id}>{category.name}</option>
                ))}
              </select>
            </label>
          ))}
          <label className="flex items-center gap-2">
            <input type="checkbox" checked={settings} onChange={(event) => setSettings(event.target.checked)} />
            {t("instances.migrate.settings")}
          </label>
          <div>
            <Button variant="primary" disabled={migrate.isPending || Object.keys(chosen).length === 0} onClick={() => migrate.mutate()}>
              {t("instances.migrate.start")}
            </Button>
          </div>
          {migrate.isSuccess && <p className="text-ink-muted">{t("instances.migrate.started")}</p>}
          {migrate.isError && <p className="text-danger">{migrate.error.message || t("common.saveFailed")}</p>}
        </fieldset>
      )}
    </div>
  );
}

/** Who each of the other instance's users is here, for watch state. */
function Accounts({ peerId }: { peerId: number }) {
  const queryClient = useQueryClient();
  const key = ["peers", peerId, "users"];
  const accounts = useQuery({ queryKey: key, queryFn: () => ok(api.GET("/peers/{id}/users", { params: { path: { id: peerId } } })) });
  const users = useQuery({ queryKey: ["users"], queryFn: () => ok(api.GET("/users")) });
  const set = useMutation({
    mutationFn: ({ account, user }: { account: number; user: number }) => ok(api.PUT("/peers/{id}/users/{peer_user_id}", {
      params: { path: { id: peerId, peer_user_id: account } }, body: { user_id: user },
    })),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: key }),
  });
  return (
    <div className="flex flex-col gap-1 text-sm">
      <h4 className="font-semibold">{t("instances.users")}</h4>
      {accounts.data?.length === 0 && <p className="text-ink-muted">{t("instances.users.none")}</p>}
      {accounts.data?.map((account) => (
        <label key={account.peer_user_id} className="flex flex-wrap items-center gap-2">
          <span>{account.name}</span>
          <select
            className={inputStyle} value={account.user_id} disabled={set.isPending}
            onChange={(event) => set.mutate({ account: account.peer_user_id, user: Number(event.target.value) })}
          >
            <option value={0}>{t("instances.users.nobody")}</option>
            {users.data?.map((user) => <option key={user.id} value={user.id}>{user.username}</option>)}
          </select>
        </label>
      ))}
      {set.isError && <p className="text-danger">{t("common.saveFailed")}</p>}
    </div>
  );
}
