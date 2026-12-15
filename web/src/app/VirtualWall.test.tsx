import { render, screen } from "@testing-library/react";
import { beforeEach, expect, test, vi } from "vitest";

import { VirtualWall } from "./VirtualWall";

// jsdom lays nothing out: give the scrolling box the size a browser would.
beforeEach(() => {
  vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockReturnValue({ width: 800, height: 600, top: 0, left: 0, right: 800, bottom: 600, x: 0, y: 0, toJSON: () => ({}) });
  Object.defineProperty(HTMLElement.prototype, "offsetHeight", { configurable: true, value: 600 });
  Object.defineProperty(HTMLElement.prototype, "offsetWidth", { configurable: true, value: 800 });
  Object.defineProperty(HTMLElement.prototype, "clientHeight", { configurable: true, value: 600 });
  Object.defineProperty(HTMLElement.prototype, "clientWidth", { configurable: true, value: 800 });
});

test("only the rows in view are in the page, however many items there are", () => {
  const items = Array.from({ length: 2000 }, (_, index) => ({ id: index }));
  render(<VirtualWall items={items} itemKey={(item) => String(item.id)} estimate={100} gap={0} render={(item) => <span data-testid="item">{item.id}</span>} />);
  const shown = screen.getAllByTestId("item");
  expect(shown.length).toBeGreaterThan(0);
  expect(shown.length).toBeLessThan(40);
  expect(shown[0]?.textContent).toBe("0");
});

test("a short wall that is wholly in view asks for more", () => {
  const onNearEnd = vi.fn();
  render(<VirtualWall items={[{ id: 1 }, { id: 2 }]} itemKey={(item) => String(item.id)} estimate={100} render={(item) => <span>{item.id}</span>} onNearEnd={onNearEnd} />);
  expect(onNearEnd).toHaveBeenCalled();
});
