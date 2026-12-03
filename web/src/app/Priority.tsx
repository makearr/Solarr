import { Link } from "@tanstack/react-router";
import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { t } from "@/lib/i18n";

import { api, ok } from "@/api/client";
import { isTierVisible, useTier } from "@/lib/useTier";
import type { components } from "@/api/schema";
import { inputStyle, labelStyle } from "@/ui/form";

import { Card, Field, SaveBar } from "./SettingsCard";

type PrioritySettings = components["schemas"]["PrioritySettings"];
type RequestShares = components["schemas"]["RequestShares"];

const DEFAULT_LANES: RequestShares = { user: 70, fresh: 20, background: 10 };
const LANES: readonly (readonly [keyof RequestShares, string, string])[] = [
  ["user", "What I am doing", "Whatever you asked for or are looking at in the interface."],
  ["fresh", "New content", "Aired in the last 48 hours or due within a week, RSS and new releases."],
  ["background", "Background fill", "Scans, enrichment and refreshing the rest of the library."],
];

/** ADR-36/ADR-55's trigger weights and freshness window, and the automatic search budget (section 9.4). */
export function Priority() {
  const tier = useTier();
  const queryClient = useQueryClient();
  const priority = useQuery({
    queryKey: ["priority"],
    queryFn: () => ok(api.GET("/priority")),
  });

  const update = useMutation({
    meta: { handlesErrors: true },
    mutationFn: (body: PrioritySettings) => ok(api.PATCH("/priority", { body })),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: ["priority"] }),
  });

  if (!isTierVisible(tier, "advanced")) {
    return <p className="text-sm text-ink-muted">{t("settings.tierGate", { tier: "Advanced" })}</p>;
  }
  if (priority.error !== null || !priority.data) return null;

  return (
    <section className="flex flex-col gap-3">
      <p className="text-sm text-ink-muted">
        {t("searching.movedHere")} <Link to="/settings/searching" className="text-accent hover:underline">{t("searching.link")}</Link>
      </p>
      <PriorityForm priority={priority.data} onSave={(body) => update.mutate(body)} busy={update.isPending} />
      {update.isError && <p className="text-sm text-danger">{t("importLists.refused")}</p>}
    </section>
  );
}

function PriorityForm({ priority, onSave, busy }: { priority: PrioritySettings; onSave: (body: PrioritySettings) => void; busy: boolean }) {
  const [userRequestWeight, setUserRequestWeight] = useState(priority.user_request_weight);
  const [newReleaseWeight, setNewReleaseWeight] = useState(priority.new_release_weight);
  const [gapWeight, setGapWeight] = useState(priority.gap_weight);
  const [upgradeWeight, setUpgradeWeight] = useState(priority.upgrade_weight);
  const [newReleaseDays, setNewReleaseDays] = useState(priority.new_release_days);
  const [rssFreshHours, setRssFreshHours] = useState(priority.rss_fresh_hours ?? 48);
  const [lanes, setLanes] = useState<RequestShares>(priority.request_shares ?? DEFAULT_LANES);

  const dirty =
    userRequestWeight !== priority.user_request_weight ||
    newReleaseWeight !== priority.new_release_weight ||
    gapWeight !== priority.gap_weight ||
    upgradeWeight !== priority.upgrade_weight ||
    newReleaseDays !== priority.new_release_days ||
    rssFreshHours !== (priority.rss_fresh_hours ?? 48) ||
    LANES.some(([key]) => lanes[key] !== (priority.request_shares ?? DEFAULT_LANES)[key]);

  const submit = () =>
    onSave({
      user_request_weight: userRequestWeight,
      new_release_weight: newReleaseWeight,
      gap_weight: gapWeight,
      upgrade_weight: upgradeWeight,
      new_release_days: newReleaseDays,
      searches_per_hour: priority.searches_per_hour,
      rss_fresh_hours: rssFreshHours,
      hunt_mode: priority.hunt_mode,
      request_shares: lanes,
    });

  return (
    <form
      className="flex flex-col gap-4"
      onSubmit={(event) => {
        event.preventDefault();
        submit();
      }}
    >
      <Card
        title="Urgency"
        help="How urgently each kind of wish is fetched: a bigger weight is searched sooner. Waiting also raises an item's urgency, so nothing starves."
      >
        <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
          <WeightField label="User request" value={userRequestWeight} onChange={setUserRequestWeight} />
          <WeightField label="New release" value={newReleaseWeight} onChange={setNewReleaseWeight} />
          <WeightField label="Gap" value={gapWeight} onChange={setGapWeight} />
          <WeightField label="Upgrade" value={upgradeWeight} onChange={setUpgradeWeight} />
        </div>
        <Field
          label="Freshness window (days)"
          help="Days after release an item still counts as newly released rather than a gap."
          className="max-w-sm"
        >
          <input
            type="number"
            min={1}
            value={newReleaseDays}
           
            onChange={(event) => setNewReleaseDays(Number(event.target.value))}
            className={`${inputStyle} w-28`}
          />
        </Field>
        <Field
          label="RSS freshness window (hours)"
          help="Hours after an RSS feed first shows a release for a wanted item that it still counts as newly arrived."
          className="max-w-sm"
        >
          <input
            type="number"
            min={1}
            value={rssFreshHours}
           
            onChange={(event) => setRssFreshHours(Number(event.target.value))}
            className={`${inputStyle} w-28`}
          />
        </Field>
      </Card>

      <Card
        title={t("priority.outbound")}
        help="When a provider is busy, its waiting requests are served in these proportions; a kind nobody is waiting for gives its part to the others, so none is ever shut out."
      >
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
          {LANES.map(([key, label, help]) => (
            <Field key={key} label={label} help={help}>
              <span className="flex items-center gap-1.5">
                <input
                  type="number"
                  min={1}
                  max={1000}
                  value={lanes[key]}
                  aria-label={`${label} request share`}
                 
                  onChange={(event) => setLanes({ ...lanes, [key]: Number(event.target.value) })}
                  className={`${inputStyle} w-24`}
                />
                <span className="w-10 tabular-nums">{Math.round((lanes[key] / (lanes.user + lanes.fresh + lanes.background)) * 100)}%</span>
              </span>
            </Field>
          ))}
        </div>
      </Card>

      <SaveBar dirty={dirty} busy={busy} onSave={submit} />
    </form>
  );
}

function WeightField({
  label,
  value,
  onChange,
}: {
  label: string;
  value: number;
  onChange: (value: number) => void;
}) {
  return (
    <label className={labelStyle}>
      {label}
      <input
        type="number"
        min={0}
        value={value}
       
        onChange={(event) => onChange(Number(event.target.value))}
        className={inputStyle}
      />
    </label>
  );
}
