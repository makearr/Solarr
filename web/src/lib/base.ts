/** The path Solarr is served under behind a proxy ("" at the root); the server writes it into the page. */
export const BASE = typeof document === "undefined" ? "" : (document.querySelector<HTMLMetaElement>('meta[name="solarr-base"]')?.content ?? "");

/** The address of one of Solarr's own pages or files, from its path at the root. */
export const underBase = (path: string): string => `${BASE}${path}`;

/** The current page's path as the routes name it, without the base. */
export const pagePath = (): string => window.location.pathname.slice(BASE.length) || "/";
