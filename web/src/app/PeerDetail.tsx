import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { t, type MessageKey } from "@/lib/i18n";
import { useCategories } from "@/lib/resources";
import { Button } from "@/ui/Button";
import { HelpTip } from "@/ui/HelpTip";
import { inputStyle } from "@/ui/form";
import { ColdStorage } from "./ColdStorage";
import { PeerCompare } from "./PeerCompare";
import { PeerMigrate } from "./PeerMigrate";
import { PeerSkipped } from "./PeerSkipped";

type Folder = components["schemas"]["PeerFolder"];
type RemoteLibrary = components["schemas"]["PeerRemoteLibrary"];
type Link = components["schemas"]["PeerLink"];

/** What a new link starts with: nothing moves until the direction says so. */
export const newLink = (categoryId: number): Link => ({
  category_id: categoryId, direction: "pull", files: "none", sync_removals: false, acquire: "either", sync_watch: false, send_new: false, accept_new: false, keep_removals: false,
});

/** The paired instance's folders, and which of its libraries go with which here. */
export function PeerDetail({ peerId, name, url, watch }: { peerId: number; name: string; url: string; watch: boolean }) {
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
        <HelpTip>{t("instances.detail.foldersHelp")}</HelpTip>
        <Button className="ml-auto" disabled={detect.isPending} onClick={() => detect.mutate()}>{t("instances.detail.detect")}</Button>
      </div>
      <ul className="flex flex-col gap-2">
        {detail.data.folders.map((folder) => <FolderRow key={folder.root_id} peerId={peerId} folder={folder} onChanged={changed} />)}
      </ul>
      {detail.data.folders.length === 0 && <p className="text-sm text-ink-muted">{t("instances.detail.noFolders")}</p>}
      <h4 className="flex items-center gap-1 text-sm font-semibold">{t("instances.detail.libraries")}<HelpTip>{t("instances.detail.librariesHelp")}</HelpTip></h4>
      <ul className="flex flex-col gap-2">
        {detail.data.libraries.map((library) => <LibraryRow key={library.id} peerId={peerId} library={library} onChanged={changed} />)}
      </ul>
      {detail.data.libraries.length === 0 && <p className="text-sm text-ink-muted">{t("instances.detail.noLibraries")}</p>}
      {detail.data.libraries.some((library) => library.links.length > 0) && <SyncNow peerId={peerId} onDone={changed} />}
      {detail.data.libraries.length > 0 && <PeerMigrate peerId={peerId} name={name} url={url} libraries={detail.data.libraries} onDone={changed} />}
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
      {folder.state === "shared" && !folder.confirmed && <span className="text-xs text-warn">{t("instances.folder.unconfirmed")}</span>}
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
        <div key={link.category_id} className="flex flex-col gap-1">
          <LinkRow name={nameOf(link.category_id)} link={link} busy={save.isPending || unlink.isPending}
            onChange={(next) => save.mutate(next)} onUnlink={() => unlink.mutate(link.category_id)} />
          {(link.direction === "pull" || link.direction === "both") && link.files !== "none" && (
            <ColdStorage peerId={peerId} libraryId={library.id} link={link} busy={save.isPending} onChange={(next) => save.mutate(next)} />
          )}
          {(link.direction === "pull" || link.direction === "both") && (
            <>
              <PeerCompare peerId={peerId} categoryId={link.category_id} />
              <PeerSkipped peerId={peerId} categoryId={link.category_id} />
            </>
          )}
        </div>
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

/** The switches a link offers: what taking theirs allows, and what giving mine allows. */
export function switchesOf(link: Pick<Link, "direction">) {
  const takes = link.direction === "pull" || link.direction === "both";
  const gives = link.direction === "serve" || link.direction === "both";
  return [
    ...(takes ? (["sync_removals", "accept_new"] as const) : []),
    ...(gives ? (["send_new", "keep_removals"] as const) : []),
    "sync_watch" as const,
  ];
}

function LinkRow({ name, link, busy, onChange, onUnlink }: { name: string; link: Link; busy: boolean; onChange: (link: Link) => void; onUnlink: () => void }) {
  const choice = <K extends "direction" | "files" | "acquire">(field: K, values: readonly Link[K][]) => (
    <span className="flex items-center gap-1">
      <label className="flex items-center gap-1 text-xs">
        {t(`instances.link.${field}`)}
        <select className={inputStyle} value={link[field]} disabled={busy} onChange={(event) => onChange({ ...link, [field]: event.target.value })}>
          {values.map((value) => <option key={value} value={value}>{t(`instances.link.${field}.${value}` as MessageKey)}</option>)}
        </select>
      </label>
      <HelpTip>{t(`instances.link.${field}.help`)}</HelpTip>
    </span>
  );
  return (
    <div className="flex flex-wrap items-center gap-2">
      <span>{t("instances.library.linkedWith", { name })}</span>
      {choice("direction", ["off", "pull", "serve", "both"])}
      {choice("files", ["none", "wanted", "all"])}
      {choice("acquire", ["either", "me", "peer"])}
      {switchesOf(link).map((field) => (
        <span key={field} className="flex items-center gap-1">
          <label className="flex items-center gap-1 text-xs">
            <input type="checkbox" checked={link[field]} disabled={busy} onChange={(event) => onChange({ ...link, [field]: event.target.checked })} />
            {t(`instances.link.${field}`)}
          </label>
          <HelpTip>{t(`instances.link.${field}.hint`)}</HelpTip>
        </span>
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

/** Who each of the other instance's users is here, for watch state and user sync. */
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
  const accept = useMutation({
    mutationFn: (account: number) => ok(api.POST("/peers/{id}/users/{peer_user_id}/role", { params: { path: { id: peerId, peer_user_id: account } } })),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: key }),
  });
  return (
    <div className="flex flex-col gap-1 text-sm">
      <h4 className="flex items-center gap-1 font-semibold">{t("instances.users")}<HelpTip>{t("instances.users.help")}</HelpTip></h4>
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
          {account.offered_role && (
            <>
              <Button disabled={accept.isPending} onClick={(event) => { event.preventDefault(); accept.mutate(account.peer_user_id); }}>
                {t(`instances.users.accept.${account.offered_role}`)}
              </Button>
              <HelpTip>{t("instances.users.acceptHelp")}</HelpTip>
            </>
          )}
        </label>
      ))}
      {accept.isError && <p className="text-danger">{t("common.saveFailed")}</p>}
      {set.isError && <p className="text-danger">{t("common.saveFailed")}</p>}
    </div>
  );
}
