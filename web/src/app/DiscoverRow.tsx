import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { EyeOff, Plus } from "lucide-react";
import { Link } from "@tanstack/react-router";
import { useState } from "react";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { t } from "@/lib/i18n";
import { useDiscoverLibraries } from "@/lib/resources";
import { usePreference } from "@/lib/usePreference";
import { useIsAdministrator } from "@/lib/useAdministrator";
import { remoteImage } from "@/lib/remoteImage";
import { Button } from "@/ui/Button";
import { Image } from "@/ui/Image";

import { normaliseArrangement, weightParams } from "./discover/pageRows";
import { ExternalTitle } from "./ExternalItem";
import { useRecommendationDismissal } from "./recommendationActions";
import { AddToLibrary } from "./work/AddToSolarr";
import { Status } from "./dashboard/Card";

type Recommendation = components["schemas"]["Recommendation"];

const FETCH = 12;

/** Recommendations across the caller's libraries, inside the dashboard's Suggested widget. */
export function DiscoverRow() {
  const queryClient = useQueryClient();
  const libraries = useDiscoverLibraries();
  const [adding, setAdding] = useState<Recommendation>();
  // The widget mixes the libraries as the page of all libraries does.
  const [arranged] = usePreference<unknown>("discover.page.all", null);
  const weight = weightParams(normaliseArrangement(arranged).weights);
  const row = useQuery({
    queryKey: ["discover-dashboard", weight],
    queryFn: () => ok(api.GET("/discover/dashboard", { params: { query: { limit: FETCH, weight } } })),
    enabled: (libraries.data?.length ?? 0) > 0,
    meta: { handlesErrors: true },
  });
  const { dismiss } = useRecommendationDismissal();
  const monitor = useMutation({
    mutationFn: (workId: number) => ok(api.POST("/works/{id}/monitor", { params: { path: { id: workId } }, body: { monitored: true } })),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: ["discover-dashboard"] }),
  });
  const administrator = useIsAdministrator();
  // Discover is on but nothing shows: say why instead of leaving the dashboard silent.
  if (libraries.data && libraries.data.length === 0) {
    return administrator ? <p className="text-xs text-ink-muted">{t("discover.noLibrariesOn")} <Link to="/settings/discover" className="text-accent">{t("discover.openSettings")}</Link></p> : null;
  }
  if (row.data && row.data.length === 0) {
    return <p className="text-xs text-ink-muted">{t("discover.nothingYet")} {administrator && <Link to="/settings/discover" className="text-accent">{t("discover.openSettings")}</Link>}</p>;
  }
  if (!row.data) return <Status query={row} />;
  const libraryOf = (item: Recommendation) => libraries.data?.find((library) => library.category_id === item.category_id);
  return (
    <div>
      <ul className="flex flex-col gap-2">
        {row.data.map((item) => {
          const library = libraryOf(item);
          return (
            <li key={item.id} className="flex items-center gap-2.5">
              <span className="w-9 shrink-0">
                <Image shape="poster" title={item.title} src={item.poster_url ? remoteImage(item.poster_url, "thumb") : undefined} />
              </span>
              <span className="min-w-0 flex-1">
                <span className="block truncate font-medium" title={item.title}>
                  {item.library_id ? (
                    <Link to="/works/$id" params={{ id: String(item.library_id) }} className="hover:text-accent">{item.title}</Link>
                  ) : (
                    <ExternalTitle categoryId={item.category_id} provider={item.provider} externalId={item.external_id} title={item.title} kind={item.kind} />
                  )}
                </span>
                <span className="block truncate text-xs text-ink-muted">
                  {[item.year > 0 ? item.year : "", item.rating > 0 ? item.rating.toFixed(1) : "", library?.name ?? ""].filter(Boolean).join(" · ")}
                </span>
              </span>
              <Button variant="primary" icon={<Plus aria-hidden className="size-3.5" />} disabled={!(library?.can_add ?? false)} onClick={() => (item.library_id ? monitor.mutate(item.library_id) : setAdding(item))}>
                {item.library_id ? t("discover.monitor") : t("discover.add")}
              </Button>
              <Button variant="secondary" className="px-2" aria-label={t("discover.dismiss")} title={t("discover.dismiss")} onClick={() => dismiss(item)}>
                <EyeOff aria-hidden className="size-4" />
              </Button>
            </li>
          );
        })}
      </ul>
      {adding && (
        <AddToLibrary
          candidate={{ provider: adding.provider, external_id: adding.external_id, title: adding.title, poster_url: adding.poster_url, year: adding.year, kind: adding.kind }}
          categoryId={String(adding.category_id)}
          onDone={() => {
            setAdding(undefined);
            void queryClient.invalidateQueries({ queryKey: ["discover-dashboard"] });
          }}
        />
      )}
    </div>
  );
}
