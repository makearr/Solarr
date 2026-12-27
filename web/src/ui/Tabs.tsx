import { Link, type LinkProps } from "@tanstack/react-router";

import { tabStripStyle, tabStyle } from "./TabRow";

export interface Tab {
  key: string;
  label: string;
  link: LinkProps;
}

/** Tabs whose tab is a route: linkable, kept on reload and on back. A tab the viewer may not use is left out. */
export function Tabs({ label, tabs, active }: { label: string; tabs: readonly Tab[]; active: string }) {
  return (
    <nav aria-label={label} className={tabStripStyle}>
      {tabs.map((tab) => (
        <Link key={tab.key} {...tab.link} aria-current={tab.key === active ? "page" : undefined} className={tabStyle(tab.key === active)}>
          {tab.label}
        </Link>
      ))}
    </nav>
  );
}
