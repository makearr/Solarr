import { ChevronDown, ChevronUp } from "lucide-react";
import { useState, type ReactNode } from "react";

import { t } from "@/lib/i18n";
import { ArrangeTools, idUnder, trackPointer, type ArrangeStep } from "@/ui/Arrange";

/** One row of a page being arranged: drag it onto another, or step it and take it off from its corner. */
export function ArrangedRow({ id, name, onOnto, onStep, onHide, more = [], children }: {
  id: string;
  name: string;
  onOnto: (target: string) => void;
  onStep: (by: -1 | 1) => void;
  onHide: () => void;
  /** Further steps of this row's menu. */
  more?: readonly ArrangeStep[];
  children: ReactNode;
}) {
  const [dragged, setDragged] = useState(false);
  return (
    <div
      data-row={id}
      className={`relative cursor-grab touch-none select-none rounded-[14px] border border-dashed border-accent p-3 ${dragged ? "opacity-60" : ""}`}
      onPointerDown={(event) => {
        if ((event.target as Element).closest("button")) return;
        setDragged(true);
        trackPointer(event, (at) => {
          const over = idUnder(at, "row");
          if (over && over !== id) onOnto(over);
        }, () => setDragged(false));
      }}
    >
      <div inert>{children}</div>
      <ArrangeTools
        name={name}
        steps={[
          { label: t("dashboard.edit.earlier"), Icon: ChevronUp, run: () => onStep(-1) },
          { label: t("dashboard.edit.later"), Icon: ChevronDown, run: () => onStep(1) },
          ...more,
        ]}
        onHide={onHide}
      />
    </div>
  );
}
