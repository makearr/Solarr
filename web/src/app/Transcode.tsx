import type { ReactNode } from "react";

import { PageHeader } from "@/ui/PageHeader";
import { t } from "@/lib/i18n";
import { isTierVisible, useTier } from "@/lib/useTier";

import { RetryFailed } from "./TranscodeRetryFailed";
import { TranscodeFiles } from "./TranscodeFiles";
import { TranscodeHistory, TranscodeQueue } from "./TranscodeOverview";
import { TranscodeOverviewTab, TranscodeSettingsTab } from "./TranscodeSettings";

/** One page of the conversion pipeline. */
function TranscodePage({ title, fill, children }: { title: string; fill?: boolean; children: ReactNode }) {
  const tier = useTier();
  if (!isTierVisible(tier, "advanced")) return <p className="p-6 text-sm text-ink-muted">{t("transcode.tierGate")}</p>;
  return (
    <div className="flex h-full flex-col">
      <h1 className="sr-only">{title}</h1>
      <div className="flex justify-end px-6 pt-3 empty:hidden">
        <RetryFailed />
      </div>
      <div className={fill ? "min-h-0 flex-1" : "min-h-0 flex-1 overflow-y-auto p-6"}>{children}</div>
    </div>
  );
}

export function TranscodingOverview() {
  return <TranscodePage title={t("transcode.tab.overview")}><TranscodeOverviewTab /></TranscodePage>;
}

export function TranscodingQueue() {
  return <TranscodePage title={t("transcode.tab.queue")}><TranscodeQueue /></TranscodePage>;
}

export function TranscodingFiles() {
  return <TranscodePage title={t("transcode.tab.files")} fill><TranscodeFiles /></TranscodePage>;
}

export function TranscodingHistory() {
  return <TranscodePage title={t("transcode.tab.history")}><TranscodeHistory /></TranscodePage>;
}

export function TranscodingSettings() {
  const tier = useTier();
  return (
    <div className="page-body flex h-full flex-col gap-4 overflow-y-auto">
      <PageHeader title={t("nav.transcoding")} actions={<RetryFailed />} />
      {isTierVisible(tier, "advanced") ? <TranscodeSettingsTab /> : <p className="text-sm text-ink-muted">{t("transcode.tierGate")}</p>}
    </div>
  );
}
