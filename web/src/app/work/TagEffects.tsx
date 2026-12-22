import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";

import { api, ok } from "@/api/client";
import { t } from "@/lib/i18n";

/** Which of an item's tags decide something about it, and what. */
export function TagEffects({ workId }: { workId: number }) {
  const effects = useQuery({
    queryKey: ["tag-effects", workId],
    queryFn: () => ok(api.GET("/works/{id}/tag-effects", { params: { path: { id: workId } } })),
  });
  const data = effects.data;
  if (effects.isError) return <p className="text-xs text-danger">{t("tagEffects.failed")}</p>;
  if (!data || data.tags.length === 0) return null;
  return (
    <ul className="flex flex-col gap-0.5 text-xs text-ink-muted" aria-label={t("tagEffects.title")}>
      {data.tags.map((tag) => {
        const does = [
          tag.release_filters && t(data.own_release_filters ? "tagEffects.filtersOverruled" : "tagEffects.filters"),
          tag.quality_profile && t(tag.profile_overruled ? "tagEffects.profileOverruled" : "tagEffects.profile", { name: tag.quality_profile }),
          tag.indexers.length > 0 && t("tagEffects.indexers", { names: tag.indexers.join(", ") }),
          tag.webhooks.length > 0 && t("tagEffects.webhooks", { names: tag.webhooks.join(", ") }),
        ].filter(Boolean);
        return (
          <li key={tag.id}>
            <Link to="/settings/tags" search={{ tag: tag.id }} className="text-accent hover:underline">
              {tag.name}
            </Link>
            {tag.via && ` ${t("tagEffects.via", { name: tag.via })}`}: {does.join("; ")}
          </li>
        );
      })}
    </ul>
  );
}
