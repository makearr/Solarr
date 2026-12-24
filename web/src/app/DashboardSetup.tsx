import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Check, Circle, X } from "lucide-react";

import { api, ok } from "@/api/client";
import { t } from "@/lib/i18n";
import { useSetupDismissed, useSetupHidden } from "@/lib/interfacePreferences";
import { useLibraries, useRootFolders } from "@/lib/resources";
import { setupSteps, shownSteps } from "@/lib/setupSteps";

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
  return (
    <section className="flex flex-col gap-2">
      <div className="flex items-baseline justify-between">
        <h2 className="text-xs font-medium uppercase tracking-wide text-ink-muted">{t("setup.title")}</h2>
        <button
          type="button"
          onClick={() => setDismissed(true)}
          aria-label={t("setup.dismiss")}
          title={t("setup.dismiss")}
          className="rounded-md p-0.5 text-ink-muted hover:text-ink focus-visible:outline-2 focus-visible:outline-accent"
        >
          <X aria-hidden className="size-4" />
        </button>
      </div>
      <ol className="flex flex-col gap-1">
        {steps.map((step) => (
          <li key={step.key} className="flex items-center gap-1">
            <Link
              to={step.to}
              className="flex flex-1 items-center gap-2 rounded-md border border-border-subtle bg-surface px-3 py-2 text-sm hover:border-accent
                         focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent"
            >
              {step.done
                ? <Check aria-hidden className="size-4 shrink-0 text-ok" />
                : <Circle aria-hidden className="size-4 shrink-0 text-ink-muted" />}
              <span className={step.done ? "text-ink-muted line-through" : ""}>{t(step.label)}</span>
            </Link>
            <button
              type="button"
              onClick={() => setHidden([...hidden, step.key])}
              aria-label={t("setup.hideStep", { step: t(step.label) })}
              title={t("setup.hideStep", { step: t(step.label) })}
              className="rounded-md p-1 text-ink-muted hover:text-ink focus-visible:outline-2 focus-visible:outline-accent"
            >
              <X aria-hidden className="size-4" />
            </button>
          </li>
        ))}
      </ol>
    </section>
  );
}
