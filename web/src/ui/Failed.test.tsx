import { render, screen } from "@testing-library/react";
import { expect, test } from "vitest";

import { ReadFailed } from "./Failed";

test("a part that was read says nothing", () => {
  for (const error of [null, undefined, { status: 403 }]) {
    const { container, unmount } = render(<ReadFailed error={error} />);
    expect(container.textContent).toBe("");
    unmount();
  }
});

test("a part that could not be read says so", () => {
  render(<ReadFailed error={{ status: 500 }} />);
  expect(screen.getByRole("alert")).toBeDefined();
});
