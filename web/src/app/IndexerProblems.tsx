import type { components } from "@/api/schema";
import { t } from "@/lib/i18n";

type IndexerSearchError = components["schemas"]["IndexerSearchError"];

/** Names each indexer a search went without, so a missing release is not a mystery (ADR-37). */
export function IndexerProblems({ problems }: { problems: IndexerSearchError[] | undefined }) {
  return (
    <>
      {(problems ?? []).map((problem) => (
        <p key={problem.indexer_id} className="text-xs text-warn">
          {problem.too_slow
            ? t("indexerProblems.didNotAnswerWithin20Seconds", { indexer_name: problem.indexer_name })
            : t("indexerProblems.failed", { indexer_name: problem.indexer_name, error: shortReason(problem.error) })}
        </p>
      ))}
    </>
  );
}

/** The last two links of a Go error chain -- "connect: no route to host" -- not the whole URL. */
function shortReason(error: string): string {
  return error.split(": ").slice(-2).join(": ");
}
