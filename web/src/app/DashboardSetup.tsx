import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Check, Circle, X } from "lucide-react";

import { api, ok } from "@/api/client";
import { t } from "@/lib/i18n";
import { useSetupDismissed, useSetupHidden } from "@/lib/interfacePreferences";
import { useLibraries, useRootFolders } from "@/lib/resources";
import { setupSteps, shownSteps, type SetupStep } from "@/lib/setupSteps";

/** What an administrator still has to connect before Solarr does its job; each step goes by being done or hidden. */
export function SetupChecklist() {
  const [dismissed, setDismissed] = useSetupDismissed();
  const [hidden, setHidden] = useSetupHidden();
  const enabled = !dismissed;
  const libraries = useLibraries();
  const rootFolders = useRootFolders();
  const indexers = useQuery({ queryKey: ["indexers"], queryFn: () => ok(api.GET("/indexers")), enabled });
  const downloaders = useQuery({ queryKey: ["downloaders"], queryFn: () => ok(api.GET("/downloaders")), enabled });
  const providers = useQuery({
    queryKey: ["metadata-providers"],
    queryFn: async () => {
      const { data, error } = await api.GET("/metadata/providers");
      if (error) throw error;
      return data.providers;
    },
    enabled,
  });
  const mediaServers = useQuery({ queryKey: ["media-servers"], queryFn: () => ok(api.GET("/media-servers")), enabled });
  const webhooks = useQuery({ queryKey: ["webhooks"], queryFn: () => ok(api.GET("/webhooks")), enabled });
  const backups = useQuery({ queryKey: ["backups"], queryFn: () => ok(api.GET("/system/backups")), enabled });
  const arrApps = useQuery({ queryKey: ["arr-instances"], queryFn: () => ok(api.GET("/arr/instances")), enabled });
  if (dismissed || !libraries.data || !rootFolders.data || !indexers.data || !downloaders.data || !providers.data) return null;
  if (!mediaServers.data || !webhooks.data || !backups.data || !arrApps.data) return null;

  const steps = shownSteps(setupSteps({
    libraries: libraries.data.length, rootFolders: rootFolders.data.length, indexers: indexers.data.length, downloaders: downloaders.data.length,
    providers: providers.data, mediaServers: mediaServers.data.length, notifications: webhooks.data.length, backups: backups.data.length, arrApps: arrApps.data.length,
  }), hidden);
  if (steps.length === 0) return null;
  const open = steps.filter((step) => !step.done);
  const finished = steps.filter((step) => step.done);

  const entry = (step: SetupStep) => (
    <li key={step.key} className="flex items-center gap-1 rounded-lg border border-border-subtle bg-canvas pr-1 hover:border-accent">
      <Link to={step.to} className="flex min-w-0 flex-1 items-center gap-2 px-3 py-2 text-sm focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent">
        {step.done
          ? <Check aria-hidden className="size-4 shrink-0 text-ok" />
          : <Circle aria-hidden className="size-4 shrink-0 text-ink-muted" />}
        <span className={`min-w-0 ${step.done ? "text-ink-muted line-through" : ""}`}>{t(step.label)}</span>
      </Link>
      <button
        type="button"
        onClick={() => setHidden([...hidden, step.key])}
        aria-label={t("setup.hideStep", { step: t(step.label) })}
        title={t("setup.hideStep", { step: t(step.label) })}
        className="shrink-0 rounded-md p-1 text-ink-muted hover:text-ink focus-visible:outline-2 focus-visible:outline-accent"
      >
        <X aria-hidden className="size-4" />
      </button>
    </li>
  );
  const grid = "grid gap-2 sm:grid-cols-2 lg:grid-cols-3 2xl:grid-cols-4";

  return (
    <section aria-label={t("setup.title")} className="flex flex-col gap-3 rounded-[14px] border border-border-subtle bg-surface p-4">
      <div className="flex items-baseline gap-3">
        <h2 className="text-sm font-semibold">{t("setup.title")}</h2>
        <span className="mr-auto text-xs text-ink-muted">{t("setup.done", { done: finished.length, total: steps.length })}</span>
        <button
          type="button"
          onClick={() => setDismissed(true)}
          aria-label={t("setup.dismiss")}
          title={t("setup.dismiss")}
          className="self-center rounded-md p-0.5 text-ink-muted hover:text-ink focus-visible:outline-2 focus-visible:outline-accent"
        >
          <X aria-hidden className="size-4" />
        </button>
      </div>
      <progress aria-hidden max={steps.length} value={finished.length} className="h-1 w-full appearance-none overflow-hidden rounded-full [&::-moz-progress-bar]:bg-accent [&::-webkit-progress-bar]:bg-border-subtle [&::-webkit-progress-value]:bg-accent" />
      {open.length > 0 && <ol className={grid}>{open.map(entry)}</ol>}
      {finished.length > 0 && (
        <details>
          <summary className="cursor-pointer text-xs text-ink-muted hover:text-ink">{t("setup.finished", { count: finished.length })}</summary>
          <ol className={`mt-2 ${grid}`}>{finished.map(entry)}</ol>
        </details>
      )}
    </section>
  );
}
