import { useNavigate, useSearch } from "@tanstack/react-router";

import { t } from "@/lib/i18n";
import { isTierVisible, useTier } from "@/lib/useTier";

import { RetryFailed } from "./TranscodeRetryFailed";
import { TranscodeFiles } from "./TranscodeFiles";
import { TranscodeHistory, TranscodeQueue } from "./TranscodeOverview";
import { TranscodeOverviewTab, TranscodeSettingsTab } from "./TranscodeSettings";

export const TRANSCODE_PAGES = ["overview", "queue", "files", "history", "settings"] as const;
export type TranscodePage = (typeof TRANSCODE_PAGES)[number];

/** Manage > Transcode: the conversion pipeline on five tabs; the tab lives in the address (`?page=`). */
export function Transcode() {
  const navigate = useNavigate();
  const { page } = useSearch({ strict: false }) as { page?: string };
  const tier = useTier();
  const active: TranscodePage = TRANSCODE_PAGES.find((one) => one === page) ?? "overview";
  if (!isTierVisible(tier, "advanced")) return <p className="p-6 text-sm text-ink-muted">{t("transcode.tierGate")}</p>;
  return (
    <div className="flex h-full flex-col">
      <h1 className="sr-only">{t("transcode.page")}</h1>
      <nav aria-label={t("transcode.pages")} className="flex flex-wrap gap-x-1 border-b border-border-subtle px-6 pt-4 text-sm">
        {TRANSCODE_PAGES.map((one) => (
          <button
            key={one}
            type="button"
            aria-current={one === active ? "page" : undefined}
            onClick={() => void navigate({ to: ".", replace: true, search: (previous: Record<string, unknown>) => ({ ...previous, page: one }) })}
            className={`-mb-px rounded-t-md border-b-2 px-3 py-1.5 focus-visible:outline-2 focus-visible:outline-accent ${
              one === active ? "border-accent font-medium text-ink" : "border-transparent text-ink-muted hover:text-ink"
            }`}
          >
            {t(`transcode.tab.${one}`)}
          </button>
        ))}
        <RetryFailed />
      </nav>
      {active === "files" ? (
        <div className="min-h-0 flex-1">
          <TranscodeFiles />
        </div>
      ) : (
        <div className="min-h-0 flex-1 overflow-y-auto p-6">
          {active === "overview" && <TranscodeOverviewTab />}
          {active === "queue" && <TranscodeQueue />}
          {active === "history" && <TranscodeHistory />}
          {active === "settings" && <TranscodeSettingsTab />}
        </div>
      )}
    </div>
  );
}
