import type { ComponentProps } from "react";

import { PageHeader } from "@/ui/PageHeader";

/** A list's head: the page's own title, or a section heading where the list is part of a longer page. */
export function SectionHeader({ embedded, ...header }: ComponentProps<typeof PageHeader> & { embedded: boolean }) {
  if (!embedded) return <PageHeader {...header} />;
  return (
    <div className="flex flex-col gap-1">
      <div className="flex flex-wrap items-center justify-end gap-2">
        {header.title && <h2 className="mr-auto text-base font-medium">{header.title}</h2>}
        {header.actions}
      </div>
      {header.facts}
    </div>
  );
}
