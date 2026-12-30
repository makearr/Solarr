import { Link, type LinkProps } from "@tanstack/react-router";
import { ArrowRight } from "lucide-react";

import { t } from "@/lib/i18n";

/** The main button at the top of a preview or side panel: the previewed item's own page. */
export function OpenPageButton(target: Pick<LinkProps, "to" | "params" | "search">) {
  return (
    <Link data-open-page {...target} className="flex items-center justify-center gap-2 rounded-md bg-accent-fill py-2.5 text-sm font-semibold text-accent-ink hover:opacity-90 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent">
      {t("workPanel.openPage")}
      <ArrowRight aria-hidden className="size-4" />
    </Link>
  );
}
