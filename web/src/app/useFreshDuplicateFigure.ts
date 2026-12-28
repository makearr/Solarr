import { useQueryClient } from "@tanstack/react-query";
import { useEffect } from "react";

/** The server renews the duplicate figure when a list is scanned; the tabs and the badge are read again then. */
export function useFreshDuplicateFigure(scannedAt: string | undefined) {
  const queryClient = useQueryClient();
  useEffect(() => {
    if (scannedAt?.replaceAll("|", "")) void queryClient.invalidateQueries({ queryKey: ["files-counts"] });
  }, [scannedAt, queryClient]);
}
