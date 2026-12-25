import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { formatBytes } from "@/lib/format";
import { t } from "@/lib/i18n";
import { useCategories } from "@/lib/resources";
import { Button } from "@/ui/Button";
import { inputStyle } from "@/ui/form";
import { RemoveButton } from "@/ui/RemoveButton";

type RemoteLibrary = components["schemas"]["PeerRemoteLibrary"];
type Progress = components["schemas"]["PeerMigrationProgress"];

interface Choices {
  libraries: number;
  keys: boolean;
  apiKey: string;
  encrypted: boolean;
  confirmed: boolean;
}

/** Whether a migration can be started: keys need a key to ask with, and a confirmation where the way is not encrypted. */
export function canMigrate({ libraries, keys, apiKey, encrypted, confirmed }: Choices): boolean {
  if (libraries === 0) return false;
  return !keys || (apiKey.trim() !== "" && (encrypted || confirmed));
}

/** Takes chosen libraries over from a paired instance, with what else is ticked, and says how far it is. */
export function PeerMigrate({ peerId, name, url, libraries, onDone }: {
  peerId: number; name: string; url: string; libraries: RemoteLibrary[]; onDone: () => void;
}) {
  const categories = useCategories();
  const queryClient = useQueryClient();
  const [open, setOpen] = useState(false);
  // By their library id: a library here, 0 for a new one, absent to leave it.
  const [chosen, setChosen] = useState<Record<number, number>>({});
  const [settings, setSettings] = useState(false);
  const [users, setUsers] = useState(false);
  const [connections, setConnections] = useState(false);
  const [apiKey, setAPIKey] = useState("");
  const [confirmed, setConfirmed] = useState(false);
  const encrypted = url.toLowerCase().startsWith("https://");
  const keys = users || connections;
  const path = { params: { path: { id: peerId } } };
  const progressKey = ["peers", peerId, "migration"];
  const progress = useQuery({
    queryKey: progressKey,
    queryFn: () => ok(api.GET("/peers/{id}/migrate", path)),
    refetchInterval: (query) => (query.state.data?.libraries.some((one) => one.state !== "done" || one.files_pending > 0) ? 3000 : false),
  });
  const migrate = useMutation({
    mutationFn: () => ok(api.POST("/peers/{id}/migrate", {
      ...path,
      body: {
        settings, users, connections,
        ...(keys ? { api_key: apiKey.trim(), confirm_plain: !encrypted && confirmed } : {}),
        libraries: Object.entries(chosen).map(([library, category]) => ({ library_id: Number(library), category_id: category })),
      },
    })),
    onSuccess: () => {
      onDone();
      setChosen({});
      setAPIKey("");
      setConfirmed(false);
      void queryClient.invalidateQueries({ queryKey: progressKey });
    },
  });
  const choose = (library: number, value: string) => {
    const next = { ...chosen };
    if (value === "") delete next[library];
    else next[library] = Number(value);
    setChosen(next);
  };
  const box = (checked: boolean, set: (value: boolean) => void, label: string) => (
    <label className="flex items-start gap-2">
      <input type="checkbox" className="mt-1" checked={checked} onChange={(event) => set(event.target.checked)} />
      {label}
    </label>
  );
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
          {box(settings, setSettings, t("instances.migrate.settings"))}
          {box(users, setUsers, t("instances.migrate.users"))}
          {box(connections, setConnections, t("instances.migrate.connections"))}
          {keys && (
            <label className="flex flex-col gap-1">
              {t("instances.migrate.key", { name })}
              <input type="password" autoComplete="off" className={inputStyle} value={apiKey} onChange={(event) => setAPIKey(event.target.value)} />
            </label>
          )}
          {keys && !encrypted && <div className="text-warn">{box(confirmed, setConfirmed, t("instances.migrate.plain"))}</div>}
          <div>
            <Button
              variant="primary" disabled={migrate.isPending || !canMigrate({ libraries: Object.keys(chosen).length, keys, apiKey, encrypted, confirmed })}
              onClick={() => migrate.mutate()}
            >
              {t("instances.migrate.start")}
            </Button>
          </div>
          {migrate.data && (
            <p className="text-ink-muted">
              {t("instances.migrate.started")}{" "}
              {keys && t("instances.migrate.made", {
                users: migrate.data.users, indexers: migrate.data.indexers, clients: migrate.data.download_clients, keys: migrate.data.provider_keys,
              })}
            </p>
          )}
          {migrate.isError && <p className="text-danger">{migrate.error.message || t("common.saveFailed")}</p>}
        </fieldset>
      )}
      {progress.data && progress.data.libraries.length > 0 && (
        <MigrationProgress peerId={peerId} name={name} libraries={progress.data.libraries} onChanged={onDone} />
      )}
    </div>
  );
}

function MigrationProgress({ peerId, name, libraries, onChanged }: { peerId: number; name: string; libraries: Progress[]; onChanged: () => void }) {
  const [kept, setKept] = useState(false);
  const path = { params: { path: { id: peerId } } };
  const done = libraries.every((one) => one.state === "done" && one.files_pending === 0);
  const turnOff = useMutation({
    mutationFn: async () => {
      const detail = await ok(api.GET("/peers/{id}/detail", path));
      const taken = new Set(libraries.map((one) => one.category_id));
      for (const library of detail.libraries) {
        for (const link of library.links.filter((one) => taken.has(one.category_id))) {
          await ok(api.PUT("/peers/{id}/libraries/{library_id}", {
            params: { path: { id: peerId, library_id: library.id } }, body: { ...link, direction: "off" },
          }));
        }
      }
    },
    onSuccess: () => { setKept(true); onChanged(); },
  });
  const remove = useMutation({
    mutationFn: () => ok(api.DELETE("/peers/{id}", path)),
    onSuccess: () => window.location.reload(),
  });
  return (
    <div className="flex flex-col gap-1 text-sm" aria-live="polite">
      <h4 className="font-semibold">{done ? t("instances.migrate.done") : t("instances.migrate.running")}</h4>
      <ul className="flex flex-col gap-1">
        {libraries.map((one) => (
          <li key={one.category_id}>
            <span className="font-medium">{one.name}</span>: {t(`instances.migrate.state.${one.state}`)}.{" "}
            {t("instances.migrate.counts", { added: one.added, updated: one.updated, files: one.files, size: formatBytes(one.bytes) })}
            {one.files_pending > 0 && " " + t("instances.migrate.pending", { count: one.files_pending })}
            {one.files_failed > 0 && " " + t("instances.migrate.filesFailed", { count: one.files_failed })}
            {one.declined + one.ambiguous + one.no_ids + one.failed > 0 &&
              " " + t("instances.sync.skipped", { declined: one.declined, ambiguous: one.ambiguous, noIds: one.no_ids, failed: one.failed })}
          </li>
        ))}
      </ul>
      {done && !kept && (
        <div className="flex flex-wrap items-center gap-2">
          <span>{t("instances.migrate.offer")}</span>
          <Button onClick={() => setKept(true)}>{t("instances.migrate.keep")}</Button>
          <Button disabled={turnOff.isPending} onClick={() => turnOff.mutate()}>{t("instances.migrate.off")}</Button>
          <RemoveButton
            aria-label={t("instances.removeLabel", { name })}
            confirm={{ title: t("instances.removeTitle"), body: t("instances.removeBody", { name }) }}
            disabled={remove.isPending} onClick={() => remove.mutate()}
          />
        </div>
      )}
      {(turnOff.isError || remove.isError) && <p className="text-danger">{t("common.saveFailed")}</p>}
    </div>
  );
}
