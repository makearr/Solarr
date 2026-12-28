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
  backdrop,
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
  /** The artwork behind the head of a deep page. */
  backdrop?: string;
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
  const trail = breadcrumbs && breadcrumbs.length > 1 && (
    <nav aria-label={t("pageHeader.breadcrumbs")} className="flex flex-wrap items-center gap-1 text-xs text-ink-muted">
      {breadcrumbs.map((crumb, index) => (
        <Fragment key={index}>
          {index > 0 && <ChevronRight aria-hidden className="size-3 shrink-0" />}
          {crumb}
        </Fragment>
      ))}
    </nav>
  );
  // A title, a person, a studio: picture left, everything about it beside it, actions last.
  if (image || breadcrumbs) {
    return (
      <header className="rise relative flex flex-col gap-2">
        {backdrop && (
          <div aria-hidden className="absolute -inset-x-4 -top-6 bottom-0 overflow-hidden sm:-inset-x-6">
            <div className="absolute inset-0 bg-cover bg-center opacity-35" style={{ backgroundImage: `url(${backdrop})` }} />
            <div className="absolute inset-0 bg-linear-to-t from-canvas to-transparent" />
          </div>
        )}
        {/* Phones keep the picture beside the title and give facts and actions the whole width. */}
        <div className={`relative grid gap-x-4 gap-y-2 sm:gap-x-5 ${image ? "grid-cols-[6rem_minmax(0,1fr)] sm:grid-cols-[12rem_minmax(0,1fr)]" : ""} ${backdrop ? "sm:grid-rows-[1fr_auto]" : "sm:grid-rows-[auto_1fr]"}`}>
          {image && <div className="min-w-0 sm:row-span-2">{image}</div>}
          <div className={`flex min-w-0 flex-col gap-2 ${backdrop ? "self-end" : "self-start"}`}>
            {trail}
            <h1 className="text-2xl leading-tight font-bold tracking-tight break-words sm:text-3xl">{title}</h1>
            {subtitle && <div className="text-sm text-ink-muted">{subtitle}</div>}
          </div>
          {(facts || actions) && (
            <div className={`flex min-w-0 flex-col gap-2 ${image ? "col-span-2 sm:col-span-1 sm:col-start-2" : ""}`}>
              {facts}
              {actions && <div className="flex flex-wrap items-center gap-2">{actions}</div>}
            </div>
          )}
        </div>
        {tabs}
      </header>
    );
  }
  return (
    <header className="rise flex flex-col gap-2">
      {heading}
      {facts}
      {tabs}
    </header>
  );
}
