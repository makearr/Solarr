import * as DropdownMenu from "@radix-ui/react-dropdown-menu";
import { useMutation, useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Download, Network, Pencil, Plug, Plus, Search, Send, Play } from "lucide-react";
import { useState, type ComponentType, type ReactNode } from "react";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { t } from "@/lib/i18n";
import { relativeTime } from "@/app/work/workFormat";
import { useTier } from "@/lib/useTier";
import { Button } from "@/ui/Button";
import { ReadFailed } from "@/ui/Failed";
import { PageHeader } from "@/ui/PageHeader";
import { withoutTwins } from "./rdownloader";

type Tone = "good" | "bad" | "quiet";

/** What a connection says about itself, and how to try it where the server can. */
interface Connection {
  key: string;
  name: string;
  state: string;
  tone: Tone;
  to: string;
  test?: () => Promise<string | undefined>;
}

const ago = (value: string) => relativeTime(Date.parse(value) / 1000);

/** A state from what the last contact said; without one only whether it is switched on. */
function state(enabled: boolean, lastOk?: string, lastError?: string): { state: string; tone: Tone } {
  if (!enabled) return { state: t("connections.off"), tone: "quiet" };
  if (lastError) return { state: t("connections.failing", { error: lastError }), tone: "bad" };
  if (lastOk) return { state: t("connections.lastContact", { ago: ago(lastOk) }), tone: "good" };
  return { state: t("connections.on"), tone: "quiet" };
}

type Test = components["schemas"]["ConnectionTestResult"];

/** The failure's words, or nothing for a test that passed. */
const failureOf = (result: Test) => (result.ok ? undefined : result.message);

/** Every connection this install has, grouped by kind; each card opens its kind's own page for changes. */
export function ConnectionsAll() {
  const advanced = useTier() !== "normal";
  const downloaders = useQuery({ queryKey: ["downloaders"], queryFn: () => ok(api.GET("/downloaders")) });
  const indexers = useQuery({ queryKey: ["indexers"], queryFn: () => ok(api.GET("/indexers")) });
  const arr = useQuery({ queryKey: ["arr-instances"], queryFn: () => ok(api.GET("/arr/instances")) });
  const servers = useQuery({ queryKey: ["media-servers"], queryFn: () => ok(api.GET("/media-servers")) });
  const peers = useQuery({ queryKey: ["peers"], queryFn: () => ok(api.GET("/peers")), enabled: advanced });
  const webhooks = useQuery({ queryKey: ["webhooks"], queryFn: () => ok(api.GET("/webhooks")), enabled: advanced });

  const groups: { key: string; title: string; icon: ComponentType<{ className?: string }>; add: string; query: { error: unknown }; items: Connection[] }[] = [
    {
      key: "downloaders", title: t("sections.downloadClients"), icon: Download, add: "/connections/downloaders", query: downloaders,
      items: withoutTwins(downloaders.data ?? []).map((one) => ({
        key: `downloader-${one.id}`, name: one.name, to: "/connections/downloaders", ...state(one.enabled),
        test: async () => failureOf(await ok(api.POST("/downloaders/{id}/test", { params: { path: { id: one.id } } }))),
      })),
    },
    {
      key: "indexers", title: t("sections.indexers"), icon: Search, add: "/connections/indexers/add", query: indexers,
      items: (indexers.data ?? []).map((one) => ({
        key: `indexer-${one.id}`, name: one.name, to: "/connections/indexers", ...state(one.enabled),
        test: async () => failureOf(await ok(api.POST("/indexers/{id}/test", { params: { path: { id: one.id } } }))),
      })),
    },
    {
      key: "arr", title: t("sections.arrApps"), icon: Plug, add: "/connections/arr", query: arr,
      items: (arr.data ?? []).map((one) => ({
        key: `arr-${one.id}`, name: one.name, to: "/connections/arr", ...state(one.enabled, one.last_synced_at, one.last_sync_error),
      })),
    },
    {
      key: "media-servers", title: t("sections.mediaServers"), icon: Play, add: "/connections/media-servers", query: servers,
      items: (servers.data ?? []).map((one) => ({
        key: `server-${one.id}`, name: one.name, to: "/connections/media-servers", ...state(one.enabled, one.last_ok_at, one.last_error),
        test: async () => {
          const result = await ok(api.POST("/media-servers/test", {
            body: {
              id: one.id, paths: one.paths,
              connection: { kind: one.kind, name: one.name, base_url: one.base_url, username: one.username, enabled: one.enabled, as_metadata: one.as_metadata, push_files: one.push_files, announce: one.announce, sync_playback: one.sync_playback },
            },
          }));
          return result.ok ? undefined : result.error;
        },
      })),
    },
    ...(advanced
      ? [
          {
            key: "instances", title: t("sections.instances"), icon: Network, add: "/connections/instances", query: peers,
            items: (peers.data ?? []).map((one) => ({
              key: `peer-${one.id}`, name: one.name, to: "/connections/instances",
              state: one.online ? t("connections.online") : t("connections.offline"), tone: (one.online ? "good" : "bad") as Tone,
            })),
          },
          {
            key: "webhooks", title: t("sections.webhooks"), icon: Send, add: "/connections/webhooks", query: webhooks,
            items: (webhooks.data ?? []).map((one) => ({
              key: `webhook-${one.id}`, name: one.name, to: "/connections/webhooks", ...state(one.enabled, one.last_at, one.last_error || undefined),
              test: async () => {
                const result = await ok(api.POST("/webhooks/{id}/test", { params: { path: { id: one.id } } }));
                return result.ok ? undefined : (result.error ?? String(result.status));
              },
            })),
          },
        ]
      : []),
  ];
  const loading = [downloaders, indexers, arr, servers].some((query) => query.isPending);
  const filled = groups.filter((group) => group.items.length > 0 || group.query.error);

  return (
    <div className="flex h-full flex-col">
      <div className="shrink-0 px-6 py-2">
        <PageHeader title={t("nav.connections")} actions={<AddConnection groups={groups} />} />
      </div>
      <div className="flex min-h-0 flex-1 flex-col gap-5 overflow-y-auto page-body">
        {!loading && filled.length === 0 && <p className="text-sm text-ink-muted">{t("connections.none")}</p>}
        {filled.map((group) => (
          <section key={group.key} className="flex flex-col gap-2">
            <h2 className="text-sm font-medium">{group.title}</h2>
            {group.query.error ? <ReadFailed error={group.query.error} /> : null}
            <ul className="grid gap-3 [grid-template-columns:repeat(auto-fill,minmax(260px,1fr))]">
              {group.items.map(({ key, ...connection }) => (
                <ConnectionCard key={key} icon={group.icon} {...connection} />
              ))}
            </ul>
          </section>
        ))}
      </div>
    </div>
  );
}

function AddConnection({ groups }: { groups: readonly { key: string; title: string; add: string }[] }) {
  return (
    <DropdownMenu.Root>
      <DropdownMenu.Trigger className="flex items-center gap-1.5 rounded-md bg-accent-fill px-3 py-1.5 text-sm text-accent-ink">
        <Plus aria-hidden className="size-4" />
        {t("connections.add")}
      </DropdownMenu.Trigger>
      <DropdownMenu.Portal>
        <DropdownMenu.Content align="end" className="z-30 min-w-48 rounded-md border border-border-subtle bg-surface p-1 shadow-lg">
          {groups.map((group) => (
            <DropdownMenu.Item key={group.key} asChild>
              <Link to={group.add as never} className="block rounded px-2 py-1.5 text-sm outline-none data-[highlighted]:bg-active data-[highlighted]:text-active-ink">
                {group.title}
              </Link>
            </DropdownMenu.Item>
          ))}
        </DropdownMenu.Content>
      </DropdownMenu.Portal>
    </DropdownMenu.Root>
  );
}

function ConnectionCard({ icon: Icon, name, state: words, tone, to, test }: Omit<Connection, "key"> & { icon: ComponentType<{ className?: string }> }) {
  const [outcome, setOutcome] = useState<{ words: ReactNode; good: boolean }>();
  const run = useMutation({
    meta: { handlesErrors: true },
    mutationFn: () => test!(),
    onSuccess: (failure) => setOutcome({ words: failure ?? t("connections.passed"), good: failure === undefined }),
    onError: (error) => setOutcome({ words: (error as { detail?: string }).detail ?? t("connections.testFailed"), good: false }),
  });
  return (
    <li className="flex flex-col gap-2 rounded-lg border border-border-subtle bg-surface p-3">
      <div className="flex items-center gap-3">
        <span className={`grid size-9 shrink-0 place-items-center rounded-lg ${tone === "bad" ? "bg-danger/15 text-danger" : "bg-accent/15 text-accent"}`}>
          <Icon className="size-4" />
        </span>
        <span className="min-w-0 flex-1">
          <span className="block truncate text-sm font-medium">{name}</span>
          <span title={words} className={`block truncate text-xs ${tone === "bad" ? "text-danger" : tone === "good" ? "text-ok" : "text-ink-muted"}`}>{words}</span>
        </span>
        {test && (
          <Button disabled={run.isPending} onClick={() => run.mutate()}>{t("mediaServers.test")}</Button>
        )}
        <Link to={to as never} aria-label={t("connections.edit", { name })} title={t("connections.edit", { name })} className="rounded-md border border-border-subtle p-1.5 text-ink-muted hover:text-ink">
          <Pencil aria-hidden className="size-3.5" />
        </Link>
      </div>
      {outcome && <p role="status" className={`text-xs break-words ${outcome.good ? "text-ok" : "text-danger"}`}>{outcome.words}</p>}
    </li>
  );
}
