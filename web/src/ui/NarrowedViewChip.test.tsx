import { fireEvent, render, screen } from "@testing-library/react";
import { expect, test, vi } from "vitest";

import { NarrowedViewChip } from "./NarrowedViewChip";

test("a restored letter and status are named, and one button drops both", () => {
  const clear = vi.fn();
  render(<NarrowedViewChip filters={{ from: "k", status: "unmonitored" }} onClear={clear} />);
  expect(screen.getByTestId("narrowed-view").textContent).toBe("Starting at K · Unmonitored");
  fireEvent.click(screen.getByRole("button", { name: "Show everything" }));
  expect(clear).toHaveBeenCalledOnce();
});

test("an unnarrowed list shows nothing", () => {
  const { container } = render(<NarrowedViewChip filters={{ q: "x" }} onClear={vi.fn()} />);
  expect(container.firstChild).toBeNull();
});
