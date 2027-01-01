import type { ReactNode } from "react";

import { t } from "@/lib/i18n";
import { problemText } from "@/lib/useNotifications";

/** What could not be done, followed by the server's reason when it gave one. */
export function Failed({ error, inline = false, className = "text-xs text-danger", children }: {
  error: unknown;
  /** Beside a button rather than on a line of its own. */
  inline?: boolean;
  className?: string;
  children: ReactNode;
}) {
  const reason = problemText(error);
  const Tag = inline ? "span" : "p";
  return (
    <Tag role="alert" className={className}>
      {children}
      {reason !== t("useNotifications.theRequestFailed") && ` ${reason}`}
    </Tag>
  );
}

/** A part of a page that could not be read. Nothing without an error, nor for a 403: the part is not the viewer's to see. */
export function ReadFailed({ error }: { error: unknown }) {
  if (error == null || (error as { status?: number }).status === 403) return null;
  return <Failed error={error}>{t("common.readFailed")}</Failed>;
}
