import type { components } from "@/api/schema";
import { t, tOr, type MessageKey } from "@/lib/i18n";

/** What adding by itself would do now: every item with the verdict. */
export function PreviewList({ data, empty }: { data: components["schemas"]["DiscoverAutoAddPreview"]; empty: MessageKey }) {
  if (data.items.length === 0) return <p className="text-sm text-ink-muted">{t(empty)}</p>;
  return (
    <div className="flex flex-col gap-2">
      <p className="text-sm font-medium">{t("discover.preview.summary", { add: data.would_add, held: data.held_back })}</p>
      <ul className="flex max-h-[50vh] flex-col gap-1 overflow-y-auto text-sm">
        {data.items.map((item, index) => (
          <li key={index} className="flex flex-col gap-0.5 border-b border-border-subtle py-1">
            <span>
              {item.title}
              {item.year ? ` (${item.year})` : ""}
              <span className="ml-2 text-xs text-ink-muted">{item.rating.toFixed(1)} · {item.votes}</span>
            </span>
            {item.would_add ? (
              <span className="text-xs text-ok">{t("discover.preview.wouldAdd")}</span>
            ) : (
              item.rejections.map((rejection) => (
                <span key={rejection.reason + (rejection.value ?? "")} className="text-xs text-ink-muted">
                  {tOr(`discover.reason.${rejection.reason}`, rejection.reason).replace("{value}", rejection.value ?? "")}
                </span>
              ))
            )}
          </li>
        ))}
      </ul>
    </div>
  );
}
