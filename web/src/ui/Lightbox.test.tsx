import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { expect, test } from "vitest";

import { Zoomable } from "./Lightbox";

function open() {
  render(
    <Zoomable original="/api/v1/images/remote?url=x&size=original" title="Example cover">
      <img src="/small.webp" alt="" />
    </Zoomable>,
  );
  fireEvent.click(screen.getByRole("button", { name: "View Example cover full size" }));
}

test("a click shows the original and a link to open it in a new tab", () => {
  open();
  expect(screen.getByRole("img", { name: "Example cover" }).getAttribute("src")).toBe("/api/v1/images/remote?url=x&size=original");
  const link = screen.getByRole("link", { name: "Open the original" });
  expect(link.getAttribute("href")).toBe("/api/v1/images/remote?url=x&size=original");
  expect(link.getAttribute("target")).toBe("_blank");
});

test("Esc and a click on the picture put it away", () => {
  open();
  fireEvent.keyDown(screen.getByRole("dialog"), { key: "Escape" });
  expect(screen.queryByRole("dialog")).toBeNull();
  cleanup();
  open();
  fireEvent.click(screen.getByRole("dialog"));
  expect(screen.queryByRole("dialog")).toBeNull();
});

test("a picture that cannot load is asked for once more, then says so instead of showing a broken image", () => {
  open();
  fireEvent.error(screen.getByRole("img", { name: "Example cover" }));
  expect(screen.getByRole("img", { name: "Example cover" }).getAttribute("src")).toBe("/api/v1/images/remote?url=x&size=original&retry=1");
  expect(screen.queryByText("The full-size picture could not be loaded.")).toBeNull();
  fireEvent.error(screen.getByRole("img", { name: "Example cover" }));
  expect(screen.getByText("The full-size picture could not be loaded.")).toBeTruthy();
});
