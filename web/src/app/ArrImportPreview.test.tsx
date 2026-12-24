import { render, screen } from "@testing-library/react";
import { expect, test, vi } from "vitest";

import { SavedFilters } from "./ArrImportPreview";

test("a saved filter with rules that have no counterpart is named with them, and none convertible leaves nothing to take", () => {
  const onChecked = vi.fn();
  const { rerender } = render(
    <SavedFilters filters={[{ name: "Followed", missing: [] }, { name: "Soon", missing: ["nextAlbum"] }]} label="Take" checked onChecked={onChecked} />,
  );
  const box = screen.getByRole<HTMLInputElement>("checkbox", { name: "Take" });
  expect([box.checked, box.disabled]).toEqual([true, false]);
  expect(screen.getByText("Followed")).toBeTruthy();
  expect(screen.getByText("Soon: left out, no such condition here (nextAlbum)")).toBeTruthy();
  box.click();
  expect(onChecked).toHaveBeenCalledWith(false);

  rerender(<SavedFilters filters={[{ name: "Soon", missing: ["nextAlbum"] }]} label="Take" checked onChecked={onChecked} />);
  expect([box.checked, box.disabled]).toEqual([false, true]);
});
