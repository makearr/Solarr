import { describe, expect, it } from "vitest";

import notifications from "./Notifications.tsx?raw";
import shell from "./Shell.tsx?raw";
import userMenu from "./UserMenu.tsx?raw";

// jsdom lays nothing out, so what keeps the header inside 390 px is asserted on the classes.
describe("header at phone width", () => {
  it("gives the search box its own row and keeps the rest from shrinking", () => {
    expect(shell).toContain("mr-auto flex min-w-0 flex-1 max-md:order-last max-md:basis-full");
    expect(shell).toContain("mr-auto shrink-0");
    expect(notifications).toContain("relative shrink-0");
    expect(userMenu).toContain("flex shrink-0 items-center gap-1.5");
  });
});
