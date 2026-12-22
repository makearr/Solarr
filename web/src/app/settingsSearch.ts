import { useQueries, useQuery } from "@tanstack/react-query";

import { api, ok } from "@/api/client";
import { t } from "@/lib/i18n";
import { settingHelp, settingName } from "@/lib/settingWords";
import { isTierVisible, type Tier } from "@/lib/useTier";

/** One setting found by name or help, and where it lives. */
export interface SettingHit {
  readonly id: string;
  readonly label: string;
  /** Words besides the label it is found by. */
  readonly keywords: string;
  readonly hint: string | undefined;
  /** The tier the person must switch to before the page draws it; absent when they already see it. */
  readonly raiseTo: Tier | undefined;
  readonly path: string;
  readonly search: Readonly<Record<string, string>>;
}

export interface LibraryRef {
  readonly id: number;
  readonly name: string;
}

/** The path and query of a setting's page; a path not from the root lies under the library. */
export function placeOf(page: string, libraryId?: number): { path: string; search: Record<string, string> } {
  const [path = "", query = ""] = page.split("?");
  return {
    path: path.startsWith("/") ? path : `/library/${libraryId}/${path}`,
    search: Object.fromEntries(new URLSearchParams(query)),
  };
}

const tierWord = (tier: Tier) => (tier === "expert" ? t("qualityProfileEditor.expert") : t("priority.advanced"));

/** Every global and per-library setting whatever its tier, loaded once the person has typed something. */
export function useSettingHits(enabled: boolean, tier: Tier, libraries: readonly LibraryRef[]): SettingHit[] {
  const registry = useQuery({
    queryKey: ["setting-registry"],
    queryFn: () => ok(api.GET("/settings/registry")),
    enabled,
    staleTime: 300_000,
  });
  const perLibrary = useQueries({
    queries: libraries.map((library) => ({
      queryKey: ["librarySettings", library.id],
      queryFn: () => ok(api.GET("/libraries/{id}/settings", { params: { path: { id: library.id } } })),
      enabled,
      staleTime: 60_000,
    })),
  });
  if (!enabled) return [];

  const hit = (id: string, name: string, keywords: string, where: string | undefined, required: Tier, page: string, libraryId?: number): SettingHit => {
    const raiseTo = isTierVisible(tier, required) ? undefined : required;
    const hint = [where, raiseTo && t("palette.needsView", { tier: tierWord(raiseTo) })].filter(Boolean).join(" · ");
    return { id, label: name, keywords, hint: hint || undefined, raiseTo, ...placeOf(page, libraryId) };
  };
  return [
    ...(registry.data ?? []).flatMap((one) =>
      one.page ? [hit(`s:${one.key}`, one.name, `${one.key} ${one.help_text ?? ""}`, t("palette.setting"), one.tier, one.page)] : [],
    ),
    ...libraries.flatMap((library, at) =>
      (perLibrary[at]?.data?.settings ?? []).flatMap((one) =>
        one.page ? [hit(`s:${library.id}:${one.key}`, settingName(one), `${one.key} ${settingHelp(one)}`, library.name, one.tier, one.page, library.id)] : [],
      ),
    ),
  ];
}
