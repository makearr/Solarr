import { useEffect, useState } from "react";
import { Check, LayoutGrid, RotateCcw } from "lucide-react";

import { t } from "@/lib/i18n";
import { useDashboardLayout, useDashboardWidgets } from "@/lib/interfacePreferences";
import { Button } from "@/ui/Button";

import { customizeAsked, customizeHandled } from "./dashboard/customize";
import { Grid } from "./dashboard/Grid";
import { add, DEFAULT_LAYOUT, fillRows, fromSections, normaliseLayout, notPlaced, type Placed, type WidgetId } from "./dashboard/layout";
import { useSwitchedOff, visibleWidgets } from "./dashboard/widgets";
import { SetupChecklist } from "./DashboardSetup";
import { SearchBox } from "./SearchBox";
import { useViewer } from "./useViewer";

/** The landing page: finding something new first, then the widgets the person arranged. */
export function Dashboard() {
  const viewer = useViewer();
  const off = useSwitchedOff();
  const [stored, save, loaded] = useDashboardLayout();
  const [sections] = useDashboardWidgets();
  const [draft, setDraft] = useState<readonly Placed[]>();
  const [asked] = useState(customizeAsked);

  const widgets = visibleWidgets(viewer, off);
  // Only the layout nobody arranged is widened; an arranged one stays as it was left.
  const byDefault = () => fillRows(DEFAULT_LAYOUT, (id) => widgets.has(id));
  const layout = draft ?? (stored ? normaliseLayout(stored) : sections.length > 0 ? fromSections(sections) : byDefault());
  // The checklist was a section of the released dashboard; whoever switched it off there does not get it back.
  const setupHidden = !stored && sections.some((entry) => entry.widget === "setup" && !entry.shown);

  const [opened, setOpened] = useState(false);
  if (asked && loaded && !opened) {
    setOpened(true);
    setDraft(layout);
  }
  const editing = draft !== undefined;
  useEffect(customizeHandled, []);
  useEffect(() => {
    if (!editing) return;
    const onKey = (event: KeyboardEvent) => {
      // An open menu takes its own Escape first and marks it handled.
      if (event.key === "Escape" && !event.defaultPrevented) setDraft(undefined);
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [editing]);

  const gallery = notPlaced(layout).filter((id) => widgets.has(id));
  const done = () => {
    save([...layout]);
    setDraft(undefined);
  };

  return (
    <div className="h-full overflow-y-auto">
      <div className="flex flex-col gap-5 p-6 max-md:p-3">
        <section className="flex flex-col items-center gap-3 py-3">
          <h1 className="text-2xl font-semibold">{t("dashboard.whatToAdd")}</h1>
          <SearchBox variant="large" />
        </section>

        {viewer.administrator && !setupHidden && <SetupChecklist />}

        <div className="flex flex-wrap items-center gap-2">
          <h2 className="mr-auto text-xl font-semibold">{t("dashboard.title")}</h2>
          {editing ? (
            <>
              <select
                aria-label={t("dashboard.addWidget", { count: gallery.length })}
                value=""
                disabled={gallery.length === 0}
                onChange={(event) => setDraft(add(layout, event.target.value as WidgetId))}
                className="rounded-md border border-border-subtle bg-surface px-2 py-1.5 text-sm"
              >
                <option value="">{t("dashboard.addWidget", { count: gallery.length })}</option>
                {gallery.map((id) => <option key={id} value={id}>{t(widgets.get(id)!.title)}</option>)}
              </select>
              <Button onClick={() => setDraft(byDefault())}><RotateCcw aria-hidden className="size-4" />{t("dashboard.reset")}</Button>
              <Button onClick={() => setDraft(undefined)}>{t("action.cancel")}</Button>
              <Button variant="primary" onClick={done}><Check aria-hidden className="size-4" />{t("dashboard.done")}</Button>
            </>
          ) : (
            <Button disabled={!loaded} onClick={() => setDraft(layout)}><LayoutGrid aria-hidden className="size-4" />{t("dashboard.customise")}</Button>
          )}
        </div>
        {editing && <p className="text-xs text-ink-muted">{t("dashboard.editHint")}</p>}

        {loaded && <Grid layout={layout} widgets={widgets} editing={editing} onChange={setDraft} />}
      </div>
    </div>
  );
}
