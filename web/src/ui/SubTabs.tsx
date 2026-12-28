import { useNavigate, useSearch } from "@tanstack/react-router";
import { t } from "@/lib/i18n";
import { chipStyle } from "@/ui/ChipLinks";

export interface SubTab {
  key: string;
  label: string;
  /** Hidden tabs are absent, never disabled. */
  hidden?: boolean;
  content: React.ReactNode;
}

/** A long settings page split into sub pages; the one shown lives in the address (`?page=`) so it survives a reload. */
export function SubTabs({ tabs }: { tabs: readonly SubTab[] }) {
  const navigate = useNavigate();
  const { page } = useSearch({ strict: false }) as { page?: string };
  const shown = tabs.filter((tab) => !tab.hidden);
  const active = shown.find((tab) => tab.key === page) ?? shown[0];
  if (!active) return null;
  return (
    <div className="flex flex-col gap-4">
      {shown.length > 1 && (
        <nav aria-label={t("qualityTargets.pages")} className="flex flex-wrap gap-1.5">
          {shown.map((tab) => (
            <button
              key={tab.key}
              type="button"
              aria-current={tab === active ? "page" : undefined}
              onClick={() => void navigate({ to: ".", replace: true, search: (previous: Record<string, unknown>) => ({ ...previous, page: tab.key }) })}
              className={chipStyle(tab === active)}
            >
              {tab.label}
            </button>
          ))}
        </nav>
      )}
      <div className="settings-grid">{active.content}</div>
    </div>
  );
}
