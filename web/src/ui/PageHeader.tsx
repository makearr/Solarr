import { ChevronRight } from "lucide-react";
import { Fragment, useContext, type ReactNode } from "react";
import { createPortal } from "react-dom";

import { t } from "@/lib/i18n";

import { PageHeadContext } from "./pageHead";

/** The head of every page: breadcrumbs on a deep page, image left, title and subtitle, facts below, the primary action on the
 *  right, and the page's tab row underneath. */
export function PageHeader({
  breadcrumbs,
  crumb,
  tabs,
  image,
  title,
  subtitle,
  facts,
  actions,
}: {
  /** The trail above the title, outermost first; each a link except the last, which is the page itself. */
  breadcrumbs?: readonly ReactNode[];
  /** The place the page belongs to, before its name: "Library / Page". */
  crumb?: ReactNode;
  tabs?: ReactNode;
  image?: ReactNode;
  title: ReactNode;
  subtitle?: ReactNode;
  facts?: ReactNode;
  actions?: ReactNode;
}) {
  const head = useContext(PageHeadContext);
  // A deep page keeps its trail and picture together; any other title goes above the tabs when the page has them.
  const slot = image || breadcrumbs ? null : head.slot;
  const place = crumb ?? (slot ? head.crumb : undefined);
  const heading = (
    <div className="flex flex-wrap items-start gap-x-4 gap-y-2">
      <div className="min-w-[12rem] flex-1">
        <h1 className="text-[1.375rem] leading-tight font-bold tracking-tight">
          {place && <span className="font-medium text-ink-muted">{place} / </span>}
          {(slot && head.title) || title}
        </h1>
        {subtitle && <div className="text-sm text-ink-muted">{subtitle}</div>}
      </div>
      {actions && <div className="flex flex-wrap items-center gap-2">{actions}</div>}
    </div>
  );
  if (slot) {
    return (
      <>
        {createPortal(heading, slot)}
        {(facts || tabs) && (
          <header className="rise flex flex-col gap-2">
            {facts}
            {tabs}
          </header>
        )}
      </>
    );
  }
  return (
    <header className="rise flex flex-col gap-2">
      {breadcrumbs && breadcrumbs.length > 1 && (
        <nav aria-label={t("pageHeader.breadcrumbs")} className="flex flex-wrap items-center gap-1 text-xs text-ink-muted">
          {breadcrumbs.map((crumb, index) => (
            <Fragment key={index}>
              {index > 0 && <ChevronRight aria-hidden className="size-3 shrink-0" />}
              {crumb}
            </Fragment>
          ))}
        </nav>
      )}
      <div className="flex flex-col gap-4 sm:flex-row sm:items-start">
        {image && <div className="w-40 shrink-0">{image}</div>}
        <div className="flex min-w-0 flex-1 flex-col gap-2">
          {heading}
          {facts}
        </div>
      </div>
      {tabs}
    </header>
  );
}
