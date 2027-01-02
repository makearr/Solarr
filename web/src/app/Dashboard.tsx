import { useEffect, useState } from "react";

import { t } from "@/lib/i18n";
import { useDashboardLayout, useDashboardWidgets } from "@/lib/interfacePreferences";
import { CustomizeControls, useCustomize } from "@/ui/Customize";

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
  const [asked] = useState(customizeAsked);

  const widgets = visibleWidgets(viewer, off);
  // Only the layout nobody arranged is widened; an arranged one stays as it was left.
  const byDefault = () => fillRows(DEFAULT_LAYOUT, (id) => widgets.has(id));
  const saved = stored ? normaliseLayout(stored) : sections.length > 0 ? fromSections(sections) : byDefault();
  const customize = useCustomize<readonly Placed[]>(saved, (next) => save([...next]));
  const { value: layout, editing } = customize;
  // The checklist was a section of the released dashboard; whoever switched it off there does not get it back.
  const setupHidden = !stored && sections.some((entry) => entry.widget === "setup" && !entry.shown);

  const [opened, setOpened] = useState(false);
  if (asked && loaded && !opened) {
    setOpened(true);
    customize.start();
  }
  useEffect(customizeHandled, []);

  const gallery = notPlaced(layout).filter((id) => widgets.has(id));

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
          <CustomizeControls customize={customize} disabled={!loaded} onReset={() => customize.change(byDefault())}>
            <select
              aria-label={t("dashboard.addWidget", { count: gallery.length })}
              value=""
              disabled={gallery.length === 0}
              onChange={(event) => customize.change(add(layout, event.target.value as WidgetId))}
              className="rounded-md border border-border-subtle bg-surface px-2 py-1.5 text-sm"
            >
              <option value="">{t("dashboard.addWidget", { count: gallery.length })}</option>
              {gallery.map((id) => <option key={id} value={id}>{t(widgets.get(id)!.title)}</option>)}
            </select>
          </CustomizeControls>
        </div>
        {editing && <p className="text-xs text-ink-muted">{t("dashboard.editHint")}</p>}

        {loaded && <Grid layout={layout} widgets={widgets} editing={editing} onChange={customize.change} />}
      </div>
    </div>
  );
}
