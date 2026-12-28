import { createContext } from "react";

/** Where a tabbed page's title goes: above the tab row, after its library's name. */
export interface PageHead {
  readonly slot: HTMLElement | null;
  readonly crumb?: string;
  /** The name the menu gives this page, which wins over the page's own. */
  readonly title?: string;
}

export const PageHeadContext = createContext<PageHead>({ slot: null });
