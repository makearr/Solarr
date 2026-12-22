import { describe, expect, it } from "vitest";

import notifications from "./Notifications.tsx?raw";
import shell from "./Shell.tsx?raw";
import userMenu from "./UserMenu.tsx?raw";

// jsdom lays nothing out, so what keeps the header inside 390 px is asserted on the classes.
describe("header at phone width", () => {
  it("lets the search box give way and nothing else", () => {
    expect(shell).toContain("flex w-72 min-w-0 shrink items-center");
    expect(shell).toContain("mr-auto shrink-0");
    expect(notifications).toContain("relative shrink-0");
    expect(userMenu).toContain("flex shrink-0 items-center gap-1.5");
  });
});
