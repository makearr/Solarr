import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useNavigate, useSearch } from "@tanstack/react-router";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { formatBytes } from "@/lib/format";
import { t, type MessageKey } from "@/lib/i18n";
import { Button } from "@/ui/Button";
import { HelpTip } from "@/ui/HelpTip";
import { PageHeader } from "@/ui/PageHeader";
import { RemoveButton } from "@/ui/RemoveButton";
import { inputStyle, labelStyle } from "@/ui/form";

import { PeerDetail } from "./PeerDetail";
import { RenameName } from "./RenameName";
import { Switch } from "./SettingsCard";

type Peer = components["schemas"]["Peer"];

export const PEERS_KEY = ["peers"];

const SWITCHES = ["share_metadata", "share_facts", "fetch_files", "sync_watch", "sync_users", "work_for"] as const;
const PRIVATE_HOST = /^(localhost|127\.|10\.|192\.168\.|172\.(1[6-9]|2\d|3[01])\.|\[?f[cd]|\[?::1)|\.(local|lan|home\.arpa)$/i;

/** Whether a key sent to this address can be read on the way: plain HTTP beyond the own network. */
export function insecureAddress(address: string): boolean {
  try {
    const parsed = new URL(address.includes("://") ? address : `http://${address}`);
    return parsed.protocol === "http:" && !PRIVATE_HOST.test(parsed.hostname) && parsed.hostname.includes(".");
  } catch {
    return false;
  }
}

/** The one word, as a message key, that says where a pairing stands. */
export function peerStateKey(peer: Pick<Peer, "state" | "online" | "incompatible" | "refused">): MessageKey {
  if (peer.state !== "active") return `instances.state.${peer.state}`;
  if (peer.incompatible) return "instances.state.incompatible";
  if (peer.refused) return "instances.state.refused";
  return peer.online ? "instances.state.online" : "instances.state.offline";
}

/** Connections > Instances: the other Solarr instances this one is paired with. */
export function Instances() {
  const navigate = useNavigate();
  const { add } = useSearch({ strict: false }) as { add?: boolean };
  const queryClient = useQueryClient();
  // Presence changes once a minute, so a plain interval keeps the states current.
  const peers = useQuery({ queryKey: PEERS_KEY, queryFn: () => ok(api.GET("/peers")), refetchInterval: 15_000 });
  const changed = () => void queryClient.invalidateQueries({ queryKey: PEERS_KEY });
  const open = (value: boolean) => void navigate({ to: "/connections/instances", search: (value ? { add: true } : {}) as never });

  return (
    <div className="page-body flex h-full flex-col gap-3 overflow-y-auto">
      <PageHeader title={t("instances.title")} />
      <p className="text-sm text-ink-muted">{t("instances.intro")}</p>
      {peers.isError && <p className="text-sm text-danger">{t("instances.couldNotRead")}</p>}
      {peers.data && peers.data.length === 0 && !add && (
        <p className="rounded-lg border border-border-subtle bg-surface p-3 text-sm text-ink-muted">{t("instances.none")}</p>
      )}
      <ul className="flex flex-col gap-2">
        {peers.data?.map((peer) => <PeerRow key={peer.id} peer={peer} onChanged={changed} />)}
      </ul>
      {add ? (
        <AddForm onDone={() => { changed(); open(false); }} onCancel={() => open(false)} />
      ) : (
        <div>
          <Button variant="primary" onClick={() => open(true)}>{t("instances.add")}</Button>
        </div>
      )}
    </div>
  );
}

function PeerRow({ peer, onChanged }: { peer: Peer; onChanged: () => void }) {
  const [detailed, setDetailed] = useState(false);
  const path = { params: { path: { id: peer.id } } };
  const act = useMutation({
    mutationFn: (action: "approve" | "enable" | "disable" | "remove") => {
      if (action === "approve") return ok(api.POST("/peers/{id}/approve", path));
      if (action === "enable") return ok(api.POST("/peers/{id}/enable", path));
      if (action === "disable") return ok(api.POST("/peers/{id}/disable", path));
      return ok(api.DELETE("/peers/{id}", path));
    },
    onSettled: onChanged,
  });
  const change = useMutation({
    mutationFn: (body: components["schemas"]["PeerChange"]) => ok(api.PATCH("/peers/{id}", { ...path, body })),
    onSettled: onChanged,
  });
  const good = peer.state === "active" && peer.online && !peer.incompatible && !peer.refused;

  return (
    <li className="flex flex-col gap-2 rounded-lg border border-border-subtle bg-surface p-3">
      <div className="flex flex-wrap items-center gap-2">
        <RenameName
          name={peer.name} mayBeEmpty hint={t("instances.nameHint", { name: peer.reported_name })} onSaved={onChanged}
          save={(name) => ok(api.PATCH("/peers/{id}", { ...path, body: { name } }))}
        />
        <span className={`rounded-full border px-1.5 py-px text-[0.6875rem] ${good ? "border-ok text-ok" : "border-border-subtle text-ink-muted"}`}>
          {t(peerStateKey(peer))}
        </span>
        {!peer.accepts_changes && <span className="rounded-full border border-border-subtle px-1.5 py-px text-[0.6875rem] text-ink-muted">{t("instances.readOnly")}</span>}
        <span className="truncate font-mono text-xs text-ink-muted">{peer.url}</span>
        <span className="ml-auto flex items-center gap-2">
          {peer.state === "offered" && (
            <Button variant="primary" disabled={act.isPending} onClick={() => act.mutate("approve")}>{t("instances.approve")}</Button>
          )}
          {peer.state === "offered" && <Button disabled={act.isPending} onClick={() => act.mutate("remove")}>{t("instances.decline")}</Button>}
          {(peer.state === "active" || peer.state === "disabled") && (
            <>
              <Switch
                label={t("instances.use", { name: peer.name })} checked={peer.state === "active"} disabled={act.isPending}
                onChange={(on) => act.mutate(on ? "enable" : "disable")}
              />
              <HelpTip>{t("instances.useHelp")}</HelpTip>
            </>
          )}
          {peer.state !== "offered" && (
            <RemoveButton
              aria-label={t("instances.removeLabel", { name: peer.name })}
              confirm={{ title: t("instances.removeTitle"), body: t("instances.removeBody", { name: peer.name }) }}
              onClick={() => act.mutate("remove")}
              disabled={act.isPending}
            />
          )}
        </span>
      </div>
      {peer.reverse && <span className="text-xs text-ink-muted">{t("instances.reverse")}</span>}
      {peer.held_removals?.map((held) => <HeldRemovals key={`${held.category_id}-${held.library_id}`} peer={peer} held={held} />)}
      {peer.state === "active" && (
        <label className="flex flex-wrap items-center gap-2 text-xs text-ink-muted">
          {t("instances.sameAddress", { answer: t(`instances.address.${peer.same_address}`) })}
          <HelpTip>{t("instances.addressModeHelp")}</HelpTip>
          <select
            className={inputStyle} value={peer.ip_mode} disabled={change.isPending} aria-label={t("instances.addressMode")}
            onChange={(event) => change.mutate({ ip_mode: event.target.value as Peer["ip_mode"] })}
          >
            {(["auto", "same", "different"] as const).map((mode) => <option key={mode} value={mode}>{t(`instances.mode.${mode}`)}</option>)}
          </select>
        </label>
      )}
      {peer.clock_skew_seconds !== undefined && (
        <span className="text-xs text-warn">{t("instances.skew", { minutes: Math.round(Math.abs(peer.clock_skew_seconds) / 60) })}</span>
      )}
      {peer.state === "active" && (
        <fieldset className="flex flex-wrap items-center gap-3 text-sm">
          <legend className="sr-only">{t("instances.shared")}</legend>
          {SWITCHES.map((key) => (
            <span key={key} className="flex items-center gap-1">
              <label className="flex items-center gap-1.5">
                <input type="checkbox" checked={peer[key]} disabled={change.isPending || (key === "work_for" && !peer.url)} onChange={(event) => change.mutate({ [key]: event.target.checked })} />
                {t(`instances.${key}`)}
              </label>
              <HelpTip>{t(`instances.${key}.help`)}</HelpTip>
            </span>
          ))}
        </fieldset>
      )}
      {peer.state === "active" && peer.fetch_files && <SpeedLimit peer={peer} busy={change.isPending} onSave={(kbps) => change.mutate({ fetch_limit_kbps: kbps })} />}
      {peer.state === "active" && !!(peer.metadata_answered || peer.facts_answered || peer.files_fetched) && (
        <span className="text-xs text-ink-muted">
          {t("instances.counters", { metadata: peer.metadata_answered ?? 0, facts: peer.facts_answered ?? 0, files: peer.files_fetched ?? 0, size: formatBytes(peer.bytes_fetched ?? 0) })}
        </span>
      )}
      {peer.state === "active" && (
        <div>
          <Button aria-expanded={detailed} onClick={() => setDetailed(!detailed)}>{t("instances.detail.open")}</Button>
        </div>
      )}
      {peer.state === "active" && detailed && <PeerDetail peerId={peer.id} name={peer.name} url={peer.url} watch={peer.sync_watch || peer.sync_users} />}
    </li>
  );
}

/** The limit is stored in kB/s and shown in MB/s; empty is no limit. */
function SpeedLimit({ peer, busy, onSave }: { peer: Peer; busy: boolean; onSave: (kbps: number) => void }) {
  const [value, setValue] = useState(peer.fetch_limit_kbps ? String(peer.fetch_limit_kbps / 1000) : "");
  const kbps = Math.max(0, Math.round(Number(value || 0) * 1000));
  return (
    <form className="flex items-center gap-2 text-xs text-ink-muted" onSubmit={(event) => { event.preventDefault(); onSave(kbps); }}>
      <HelpTip>{t("instances.speedLimit.help")}</HelpTip>
      <label className="flex items-center gap-2">
        {t("instances.speedLimit")}
        <input className={inputStyle} type="number" min="0" step="0.1" value={value} placeholder={t("instances.speedLimit.none")} onChange={(event) => setValue(event.target.value)} />
      </label>
      <Button type="submit" disabled={busy || Number.isNaN(kbps) || kbps === peer.fetch_limit_kbps}>{t("instances.speedLimit.save")}</Button>
    </form>
  );
}

function HeldRemovals({ peer, held }: { peer: Peer; held: NonNullable<Peer["held_removals"]>[number] }) {
  const queryClient = useQueryClient();
  const decide = useMutation({
    mutationFn: (keep: boolean) => ok(api.POST("/peers/{id}/libraries/{library_id}/removals", {
      params: { path: { id: peer.id, library_id: held.library_id } }, body: { category_id: held.category_id, keep },
    })),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: ["peers"] }),
  });
  return (
    <div role="alert" className="flex flex-wrap items-center gap-2 text-sm text-warn">
      <span>{t("instances.removals.waiting", { works: held.works, name: peer.name, library: held.library_name })}</span>
      <Button variant="danger" disabled={decide.isPending || decide.isSuccess} onClick={() => decide.mutate(false)}>{t("instances.removals.remove")}</Button>
      <Button disabled={decide.isPending || decide.isSuccess} onClick={() => decide.mutate(true)}>{t("instances.removals.keep")}</Button>
      {decide.isError && <span className="text-danger">{t("common.saveFailed")}</span>}
    </div>
  );
}

function AddForm({ onDone, onCancel }: { onDone: () => void; onCancel: () => void }) {
  const [url, setURL] = useState("");
  const [key, setKey] = useState("");
  const [own, setOwn] = useState(window.location.origin);
  const [failure, setFailure] = useState<string | undefined>();
  const add = useMutation({
    meta: { handlesErrors: true },
    mutationFn: () => ok(api.POST("/peers", { body: { url: url.trim(), key: key.trim(), own_url: own.trim() } })),
    onSuccess: onDone,
    onError: (error) => setFailure((error as { detail?: string }).detail ?? t("instances.refused")),
  });
  return (
    <form
      className="flex flex-col gap-3 rounded-lg border border-border-subtle bg-surface p-4" aria-label={t("instances.addTitle")}
      onSubmit={(event) => { event.preventDefault(); setFailure(undefined); add.mutate(); }}
    >
      <h3 className="text-base font-semibold">{t("instances.addTitle")}</h3>
      <label className={labelStyle}>
        {t("instances.address")}
        <input className={inputStyle} value={url} onChange={(event) => setURL(event.target.value)} placeholder="https://" />
      </label>
      {insecureAddress(url.trim()) && <p className="text-sm text-warn">{t("instances.insecure")}</p>}
      <label className={labelStyle}>
        {t("instances.key")}
        <input className={inputStyle} type="password" autoComplete="off" value={key} onChange={(event) => setKey(event.target.value)} />
        <span className="text-ink-muted">{t("instances.keyHelp")}</span>
      </label>
      <label className={labelStyle}>
        {t("instances.ownAddress")}
        <input className={inputStyle} value={own} onChange={(event) => setOwn(event.target.value)} />
        <span className="text-ink-muted">{t("instances.ownAddressHelp")}</span>
      </label>
      {failure && <p className="text-sm text-danger">{failure}</p>}
      <div className="flex gap-2">
        <Button variant="primary" type="submit" disabled={!url.trim() || !key.trim() || add.isPending}>
          {add.isPending ? t("instances.sending") : t("instances.send")}
        </Button>
        <Button type="button" onClick={onCancel}>{t("instances.cancel")}</Button>
      </div>
    </form>
  );
}
