import { useState } from "react";
import { Plus } from "lucide-react";

import { t } from "@/lib/i18n";
import { Button } from "@/ui/Button";
import { Dialog } from "@/ui/Dialog";

import { AddLibraryForm } from "./NewLibrary";

/** The Libraries page's one way to add a library: the form opens when asked for. */
export function AddLibraryButton() {
  const [open, setOpen] = useState(false);
  return (
    <>
      <Button variant="primary" onClick={() => setOpen(true)}>
        <Plus aria-hidden className="size-4" />
        {t("nav.addLibrary")}
      </Button>
      {open && (
        <Dialog title={t("nav.addLibrary")} width="wide" onClose={() => setOpen(false)}>
          <AddLibraryForm onAdded={() => setOpen(false)} />
        </Dialog>
      )}
    </>
  );
}
