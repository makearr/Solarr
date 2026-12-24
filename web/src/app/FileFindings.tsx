import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";

import { api, ok } from "@/api/client";
import { t, type MessageKey } from "@/lib/i18n";
import { Chip } from "@/ui/Chip";

/** The open findings of one file, as badges on its row; every row of a work shares one read. */
export function FileFindings({ workId, mediaObjectId }: { workId: number; mediaObjectId: number }) {
  const found = useQuery({
    queryKey: ["findings", "work", workId],
    staleTime: 30_000,
    retry: false,
    queryFn: () => ok(api.GET("/library/findings", { params: { query: { work_id: workId, limit: 200 } } })),
  });
  const mine = found.data?.items.filter((finding) => finding.media_object_id === mediaObjectId) ?? [];
  if (mine.length === 0) return null;
  return (
    <span className="flex flex-wrap gap-1">
      {mine.map((finding) => (
        <Link key={finding.id} to="/files" search={{ page: "findings", check: finding.check } as never}>
          <Chip tone={finding.nature === "safe" ? "danger" : "caution"}>{t(`finding.${finding.check}.label` as MessageKey)}</Chip>
        </Link>
      ))}
    </span>
  );
}
