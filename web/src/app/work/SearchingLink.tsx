import { Link } from "@tanstack/react-router";

import { t } from "@/lib/i18n";
import { useIsAdministrator } from "@/lib/useAdministrator";

/** From a Wanted page to the one place that says how much and what Solarr searches for on its own. */
export function SearchingLink() {
  const administrator = useIsAdministrator();
  if (!administrator) return null;
  return (
    <Link to="/settings/searching" className="text-xs text-ink-muted hover:text-ink hover:underline">
      {t("searching.link")}
    </Link>
  );
}
