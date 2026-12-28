import { useState } from "react";
import { Link, useNavigate, useSearch } from "@tanstack/react-router";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { formatBytes } from "@/lib/format";
import { t, type MessageKey } from "@/lib/i18n";
import { problemText } from "@/lib/useNotifications";
import { useWhenChanged } from "@/lib/useWhenChanged";
import { isTierVisible, useTier } from "@/lib/useTier";
import { Button } from "@/ui/Button";
import { Chip } from "@/ui/Chip";
import { ReadFailed } from "@/ui/Failed";
import { inputStyle, labelStyle } from "@/ui/form";
import { PageHeader } from "@/ui/PageHeader";
import { RemoveButton } from "@/ui/RemoveButton";

import { Card, Field, SettingRow, Switch } from "./SettingsCard";

type Node = components["schemas"]["Node"];
type NodePath = components["schemas"]["NodePath"];
type NodeUpdate = components["schemas"]["NodeUpdate"];
type Waits = components["schemas"]["NodeSettings"];

const NODES_KEY = ["nodes"];

const GROUPS = ["scan", "probe", "pictures", "fingerprint", "transcode", "files"] as const;
const LANES = ["cpu", "gpu", "audio"] as const;

const GROUP_NAMES: Record<(typeof GROUPS)[number], { name: MessageKey; help: MessageKey }> = {
  scan: { name: "nodes.groupScan", help: "nodes.groupScanHelp" },
  probe: { name: "nodes.groupProbe", help: "nodes.groupProbeHelp" },
  pictures: { name: "nodes.groupPictures", help: "nodes.groupPicturesHelp" },
  fingerprint: { name: "nodes.groupFingerprint", help: "nodes.groupFingerprintHelp" },
  transcode: { name: "nodes.groupTranscode", help: "nodes.groupTranscodeHelp" },
  files: { name: "nodes.groupFiles", help: "nodes.groupFilesHelp" },
};

const WORK_NAMES: Record<string, MessageKey> = {
  "scan.sweep": "nodes.workScan",
  "scan.directory": "nodes.workScan",
  "tags.read": "nodes.workTagsRead",
  "tags.write": "nodes.workTagsWrite",
  "audio.stream_md5": "nodes.workAudio",
  "audio.pcm_md5": "nodes.workAudio",
  "audio.decode": "nodes.workDecode",
  "audio.mean_volume": "nodes.workAudio",
  "audio.fingerprint": "nodes.workFingerprint",
  "audio.acoustic_print": "nodes.workFingerprint",
  "file.hash": "nodes.workHash",
  "file.copy": "nodes.workCopy",
  "picture.embedded": "nodes.workPictures",
  "video.hash": "nodes.workPictureHash",
  "video.pictures": "nodes.workPictures",
  "video.stash_phash": "nodes.workPictureHash",
  "video.decode_tail": "nodes.workDecode",
  "subtitle.timing": "nodes.workSubtitles",
  "transcode.produce": "nodes.workConvert",
  "comic.pages": "nodes.workPictures",
};

const PATH_STATES: Record<NodePath["state"], MessageKey> = {
  mapped: "nodes.pathMapped",
  missing: "nodes.pathMissing",
  unknown: "nodes.pathUnknown",
  disabled: "nodes.pathDisabled",
};

/** The one word for how a node stands, the worst news first. */
export function nodeStatus(node: Pick<Node, "state" | "problem" | "paused" | "presence">): MessageKey {
  if (node.state === "pending") return "nodes.statusNew";
  if (node.state === "disabled") return "nodes.statusDisabled";
  if (node.problem === "incompatible") return "nodes.statusIncompatible";
  if (node.presence === "offline") return "nodes.statusOffline";
  if (node.presence === "unreachable") return "nodes.statusUnreachable";
  if (node.paused) return "nodes.statusPaused";
  return "nodes.statusOnline";
}

/** Settings -> Nodes: the machines that take work from this instance, and what each may do. */
export function NodesSettings() {
  const tier = useTier();
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const { node: open } = useSearch({ strict: false }) as { node?: number };
  const nodes = useQuery({
    queryKey: NODES_KEY,
    queryFn: () => ok(api.GET("/nodes")),
    // Running work and presence move on their own.
    refetchInterval: 3000,
  });
  const store = () => void queryClient.invalidateQueries({ queryKey: NODES_KEY });
  const show = (id: number | undefined) => void navigate({ to: "/nodes", search: id === undefined ? {} : { node: id } });
  const act = useMutation({
    meta: { handlesErrors: true },
    mutationFn: ({ id, action }: { id: number; action: "approve" | "disable" | "pause" | "resume" | "stop-work" | "detect" }) =>
      ok(api.POST(`/nodes/{id}/${action}`, { params: { path: { id } } })),
    onSuccess: (_data, { id, action }) => {
      store();
      if (action === "approve") show(id);
    },
  });
  const remove = useMutation({
    meta: { handlesErrors: true },
    mutationFn: (id: number) => ok(api.DELETE("/nodes/{id}", { params: { path: { id } } })),
    onSuccess: store,
  });
  const failure = act.error ?? remove.error;

  return (
    <div className="h-full overflow-y-auto">
      <div className="flex flex-col gap-4 p-6">
        <header className="flex flex-col gap-1">
          <PageHeader title={t("nodes.title")} />
          <p className="text-sm text-ink-muted">{t("nodes.intro")}</p>
        </header>
        {nodes.isError && <ReadFailed error={nodes.error} />}
        {failure && <p className="text-sm text-danger">{problemText(failure)}</p>}
        <ul className="flex flex-col gap-2">
          {nodes.data?.map((node) => (
            <li
              key={node.id}
              className={`flex flex-col gap-2 rounded-lg border bg-surface p-3 ${node.state === "pending" ? "border-accent" : "border-border-subtle"}`}
            >
              <div className="flex flex-wrap items-center gap-2">
                <span className="font-medium">{node.builtin ? t("nodes.thisInstance", { name: node.name }) : node.name}</span>
                <Chip>{t(nodeStatus(node))}</Chip>
                {node.problem === "new_key" && <span className="text-xs text-warn">{t("nodes.newKey")}</span>}
                {node.outdated.length > 0 && (
                  <span className="text-xs text-warn">{t("nodes.outdated", { groups: node.outdated.map((group) => t(GROUP_NAMES[group as (typeof GROUPS)[number]].name)).join(", ") })}</span>
                )}
                <span className="text-xs text-ink-muted">
                  {t("nodes.summary", { priority: node.priority, running: node.running.length, limit: node.max_parallel || t("nodes.noLimit") })}
                </span>
                {node.version !== "" && <span className="text-xs text-ink-muted">{node.version}</span>}
                {!node.builtin && node.presence !== "online" && node.last_seen_at && (
                  <span className="text-xs text-ink-muted">{t("nodes.lastSeen", { when: new Date(node.last_seen_at).toLocaleString() })}</span>
                )}
                <span className="ml-auto flex flex-wrap items-center gap-2">
                  {node.state === "pending" && (
                    <Button variant="primary" onClick={() => act.mutate({ id: node.id, action: "approve" })}>{t("nodes.approve")}</Button>
                  )}
                  <Button aria-expanded={open === node.id} onClick={() => show(open === node.id ? undefined : node.id)}>{t("nodes.settings")}</Button>
                  {!node.builtin && (
                    <RemoveButton
                      aria-label={t("nodes.removeLabel", { name: node.name })}
                      confirm={{ title: t("nodes.removeTitle"), body: t("nodes.removeBody", { name: node.name }) }}
                      onClick={() => remove.mutate(node.id)}
                    />
                  )}
                </span>
              </div>
              {node.running.length > 0 && (
                <ul className="flex flex-col gap-0.5 text-xs text-ink-muted">
                  {node.running.map((work, index) => (
                    <li key={index} className="truncate">
                      {t("nodes.running", { kind: t(WORK_NAMES[work.kind] ?? "nodes.workOther"), file: work.file })}
                      {work.total > 0 && ` ${Math.floor((100 * work.done) / work.total)}%`}
                    </li>
                  ))}
                </ul>
              )}
              {open === node.id && <Detail node={node} act={(action) => act.mutate({ id: node.id, action })} onSaved={store} />}
            </li>
          ))}
        </ul>
        <div className="grid items-start gap-4 [grid-template-columns:repeat(auto-fill,minmax(min(100%,420px),1fr))]">
          {nodes.data && <HowTo />}
          {isTierVisible(tier, "expert") && <NodeWaits />}
        </div>
      </div>
    </div>
  );
}

function HowTo() {
  return (
    <Card title={t("nodes.addTitle")} help={t("nodes.addHelp")}>
      <p className="text-sm text-ink-muted">{t("nodes.addText")}</p>
      <pre className="overflow-x-auto rounded-md bg-canvas p-3 font-mono text-xs">
        {t("nodes.addVariables")}
      </pre>
      <p className="text-sm">
        <Link to="/settings/user" className="text-accent underline">{t("nodes.createKey")}</Link>
      </p>
    </Card>
  );
}

function Detail({ node, act, onSaved }: { node: Node; act: (action: "disable" | "approve" | "pause" | "resume" | "stop-work" | "detect") => void; onSaved: () => void }) {
  const [draft, setDraft] = useState<NodeUpdate>({});
  const save = useMutation({
    meta: { handlesErrors: true },
    mutationFn: (body: NodeUpdate) => ok(api.PATCH("/nodes/{id}", { params: { path: { id: node.id } }, body })),
    onSuccess: () => {
      setDraft({});
      onSaved();
    },
  });
  const value = <K extends keyof NodeUpdate>(key: K) => draft[key] ?? (node[key] as NonNullable<NodeUpdate[K]>);
  const edit = (change: NodeUpdate) => setDraft({ ...draft, ...change });
  const groups = value("groups") as Record<string, boolean>;
  const lanes = value("lanes") as Record<string, number>;
  const priorities = value("priorities") as Record<string, number>;
  const dirty = Object.keys(draft).length > 0;

  return (
    <div className="flex flex-col gap-3 border-t border-border-subtle pt-3">
      <div className="grid gap-2 sm:grid-cols-3">
        {!node.builtin && (
          <Field label={t("nodes.name")}>
            <input className={inputStyle} value={value("name") as string} onChange={(event) => edit({ name: event.target.value })} />
          </Field>
        )}
        <Field label={t("nodes.priority")} help={t("nodes.priorityHelp")}>
          <input className={inputStyle} type="number" min={-1000} max={1000} value={value("priority") as number} onChange={(event) => edit({ priority: Number(event.target.value) })} />
        </Field>
        <Field label={t("nodes.parallel")} help={node.builtin ? t("nodes.parallelHelpBuiltin") : t("nodes.parallelHelp")}>
          <input className={inputStyle} type="number" min={node.builtin ? 0 : 1} max={64} value={value("max_parallel") as number} onChange={(event) => edit({ max_parallel: Number(event.target.value) })} />
        </Field>
      </div>
      <fieldset className="flex flex-col gap-3">
        <legend className="text-sm font-medium">{t("nodes.groups")}</legend>
        {GROUPS.map((group) => (
          <SettingRow key={group} label={t(GROUP_NAMES[group].name)} help={t(GROUP_NAMES[group].help)}>
            <input
              className={`${inputStyle} w-24`} type="number" min={-1000} max={1000} placeholder={String(value("priority"))}
              aria-label={t("nodes.groupPriority", { group: t(GROUP_NAMES[group].name) })} value={priorities[group] ?? ""}
              onChange={(event) => {
                const next = { ...priorities };
                if (event.target.value === "") delete next[group];
                else next[group] = Number(event.target.value);
                edit({ priorities: next });
              }}
            />
            <Switch label={t(GROUP_NAMES[group].name)} checked={groups[group] ?? false} onChange={(on) => edit({ groups: { ...groups, [group]: on } })} />
          </SettingRow>
        ))}
      </fieldset>
      {!node.builtin && (
        <>
          <fieldset className="flex flex-col gap-2">
            <legend className="text-sm font-medium">{t("nodes.lanes")}</legend>
            <p className="text-xs text-ink-muted">
              {node.engines.length > 0 ? t("nodes.engines", { engines: node.engines.join(", ") }) : t("nodes.noEngines")}
            </p>
            <div className="grid gap-2 sm:grid-cols-3">
              {LANES.map((lane) => (
                <label key={lane} className={labelStyle}>
                  {lane.toUpperCase()}
                  <input className={inputStyle} type="number" min={0} max={64} value={lanes[lane] ?? 0} onChange={(event) => edit({ lanes: { ...lanes, [lane]: Number(event.target.value) } })} />
                </label>
              ))}
            </div>
            {groups.transcode && LANES.every((lane) => !lanes[lane]) && <p className="text-xs text-warn">{t("nodes.noLanes")}</p>}
          </fieldset>
          <SettingRow label={t("nodes.transfer")} help={t("nodes.transferHelp", { free: formatBytes(node.temp_free) })}>
            <Switch label={t("nodes.transfer")} checked={value("allow_transfer") as boolean} onChange={(on) => edit({ allow_transfer: on })} />
          </SettingRow>
        </>
      )}
      <div className="flex flex-wrap items-center gap-2">
        <Button variant="primary" busy={save.isPending} disabled={!dirty} onClick={() => save.mutate(draft)}>{t("nodes.save")}</Button>
        {dirty && <Button variant="ghost" onClick={() => setDraft({})}>{t("discover.undo")}</Button>}
        <span className="ml-auto flex flex-wrap gap-2">
          <Button onClick={() => act(node.paused ? "resume" : "pause")}>{node.paused ? t("nodes.resume") : t("nodes.pause")}</Button>
          {!node.builtin && (
            <>
              <Button disabled={node.running.length === 0} onClick={() => act("stop-work")}>{t("nodes.stopWork")}</Button>
              <Button onClick={() => act(node.state === "disabled" ? "approve" : "disable")}>
                {node.state === "disabled" ? t("nodes.enable") : t("nodes.disable")}
              </Button>
              <Button onClick={() => act("detect")}>{t("nodes.detect")}</Button>
            </>
          )}
        </span>
      </div>
      {save.isError && <p className="text-sm text-danger">{problemText(save.error)}</p>}
      {!node.builtin && <Folders node={node} onSaved={onSaved} />}
    </div>
  );
}

function Folders({ node, onSaved }: { node: Node; onSaved: () => void }) {
  return (
    <fieldset className="flex flex-col gap-2">
      <legend className="text-sm font-medium">{t("nodes.folders")}</legend>
      <ul className="flex flex-col gap-2">
        {node.paths.map((folder) => (
          <FolderRow key={folder.root_folder_id} node={node} folder={folder} onSaved={onSaved} />
        ))}
      </ul>
    </fieldset>
  );
}

function FolderRow({ node, folder, onSaved }: { node: Node; folder: NodePath; onSaved: () => void }) {
  const [typed, setTyped] = useState(folder.path);
  // What the node finds replaces the field while nothing else was typed.
  useWhenChanged([folder.path], () => setTyped(folder.path));
  const params = { path: { id: node.id, rootFolderId: folder.root_folder_id } };
  const change = useMutation({
    meta: { handlesErrors: true },
    mutationFn: (body: components["schemas"]["NodePathUpdate"] | undefined) =>
      body === undefined ? ok(api.DELETE("/nodes/{id}/paths/{rootFolderId}", { params })) : ok(api.PUT("/nodes/{id}/paths/{rootFolderId}", { params, body })),
    onSuccess: onSaved,
  });
  const source = folder.source === "auto" ? t("nodes.pathAuto") : folder.source === "manual" ? t("nodes.pathManual") : "";

  return (
    <li className="flex flex-col gap-1 border-t border-border-subtle pt-2 first:border-t-0">
      <div className="flex flex-wrap items-center gap-2">
        <span className="min-w-48 flex-1 truncate font-mono text-xs">{folder.root_path}</span>
        <input
          className={`${inputStyle} min-w-48 flex-1 font-mono`} aria-label={t("nodes.pathOnNode", { path: folder.root_path })}
          value={typed} onChange={(event) => setTyped(event.target.value)}
        />
        <Button disabled={typed.trim() === "" || typed === folder.path} onClick={() => change.mutate({ path: typed.trim() })}>{t("nodes.setPath")}</Button>
        {folder.state !== "disabled" && <Button variant="ghost" onClick={() => change.mutate({ disabled: true })}>{t("nodes.disableFolder")}</Button>}
        {folder.source === "manual" && <Button variant="ghost" onClick={() => change.mutate(undefined)}>{t("nodes.automatic")}</Button>}
      </div>
      <div className="flex flex-wrap gap-2 text-xs text-ink-muted">
        <span>{t(PATH_STATES[folder.state])}</span>
        {source && <span>{source}</span>}
        {folder.state === "mapped" && <span>{folder.writable ? t("nodes.writable") : t("nodes.readOnly")}</span>}
        {folder.state === "mapped" && !folder.verified && <span className="text-warn">{t("nodes.unverified")}</span>}
      </div>
      {change.isError && <p className="text-xs text-danger">{problemText(change.error)}</p>}
    </li>
  );
}

const WAITS: readonly { key: keyof Waits; label: MessageKey; help: MessageKey; min: number; max: number }[] = [
  { key: "poll_wait_seconds", label: "nodes.pollWait", help: "nodes.pollWaitHelp", min: 1, max: 50 },
  { key: "unreachable_seconds", label: "nodes.unreachable", help: "nodes.unreachableHelp", min: 10, max: 3600 },
  { key: "offline_grace_seconds", label: "nodes.offline", help: "nodes.offlineHelp", min: 30, max: 86400 },
];

function NodeWaits() {
  const queryClient = useQueryClient();
  const stored = useQuery({ queryKey: ["node-settings"], queryFn: () => ok(api.GET("/settings/nodes")) });
  const [draft, setDraft] = useState<Partial<Waits>>({});
  const save = useMutation({
    meta: { handlesErrors: true },
    mutationFn: (body: Waits) => ok(api.PUT("/settings/nodes", { body })),
    onSuccess: (data) => {
      queryClient.setQueryData(["node-settings"], data);
      setDraft({});
    },
  });
  if (!stored.data) return null;
  const waits = { ...stored.data, ...draft };
  return (
    <Card title={t("nodes.timing")} help={t("nodes.timingHelp")}>
      <div className="grid gap-2 sm:grid-cols-3">
        {WAITS.map((wait) => (
          <Field key={wait.key} label={t(wait.label)} help={t(wait.help)}>
            <input className={inputStyle} type="number" min={wait.min} max={wait.max} value={waits[wait.key]} onChange={(event) => setDraft({ ...draft, [wait.key]: Number(event.target.value) })} />
          </Field>
        ))}
      </div>
      <div className="flex items-center gap-2">
        <Button variant="primary" busy={save.isPending} disabled={Object.keys(draft).length === 0} onClick={() => save.mutate(waits)}>{t("nodes.save")}</Button>
      </div>
      {save.isError && <p className="text-sm text-danger">{problemText(save.error)}</p>}
    </Card>
  );
}
