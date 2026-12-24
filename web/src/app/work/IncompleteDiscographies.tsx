import { t } from "@/lib/i18n";
import { Link } from "@tanstack/react-router";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { api, ok } from "@/api/client";
import { invalidatePeopleLists } from "@/lib/resources";
import { Failed, ReadFailed } from "@/ui/Failed";

/** Library-derived discovery: artists the library holds an album of whose discography has albums it does not. */
export function IncompleteDiscographies({ categoryId }: { categoryId: number }) {
  const queryClient = useQueryClient();
  const artists = useQuery({
    queryKey: ["discover-incomplete", categoryId],
    queryFn: () => ok(api.GET("/discover/incomplete", { params: { query: { category_id: categoryId, limit: 30 } } })),
  });
  const follow = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async (personId: number) => {
      await ok(api.PUT("/people/{id}/follow", {
        params: { path: { id: personId } },
        body: { category_id: categoryId, search: true },
      }));
    },
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["discover-incomplete", categoryId] });
      invalidatePeopleLists(queryClient);
    },
  });

  return (
    <section className="flex min-h-0 flex-col gap-2 overflow-y-auto">
      <h3 className="text-sm font-medium">{t("incompleteDiscographies.artistsYouHaveAlbums")}</h3>
      <p className="text-xs text-ink-muted">
        {t("incompleteDiscographies.fromYourLibraryComparedWith")}
      </p>
      {artists.isLoading && <p className="text-sm text-ink-muted">{t("downloadFolders.reading")}</p>}
      {artists.isError && <ReadFailed error={artists.error} />}
      {artists.data && artists.data.length === 0 && (
        <p className="text-sm text-ink-muted">{t("incompleteDiscographies.nothingYetThisFillsIn")}</p>
      )}
      <ul className="flex flex-col gap-1">
        {artists.data?.map((artist) => (
          <li
            key={artist.person_id}
            className="flex items-center gap-3 rounded-md border border-border-subtle bg-surface px-3 py-2 text-sm"
          >
            <Link
              to="/people/$id"
              params={{ id: String(artist.person_id) }}
              className="min-w-0 flex-1 truncate font-medium hover:underline"
            >
              {artist.name}
            </Link>
            <span className="shrink-0 text-xs tabular-nums text-ink-muted">
              {t("incompleteDiscographies.ofAlbumsMissing", { held: artist.held, total: artist.total, total2: artist.total - artist.held })}
            </span>
            {artist.monitored ? (
              <span className="shrink-0 text-xs text-ink-muted">{t("organisationIndex.followed")}</span>
            ) : (
              <button
                type="button"
                disabled={follow.isPending}
                onClick={() => follow.mutate(artist.person_id)}
                className="shrink-0 rounded-md border border-border-subtle px-2 py-1 text-xs text-ink-muted hover:text-ink disabled:opacity-50"
              >
                {t("incompleteDiscographies.monitorAndAddThe")}
              </button>
            )}
          </li>
        ))}
      </ul>
      {follow.isError && <Failed error={follow.error}>{t("incompleteDiscographies.thatCouldNotBe")}</Failed>}
    </section>
  );
}
