import { cleanup, render } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";

import { PageHeader } from "./PageHeader";
import { PageHeadContext } from "./pageHead";

describe("where a page's title goes", () => {
  afterEach(cleanup);

  const at = (slot: HTMLElement | null, breadcrumbs?: string[]) =>
    render(
      <PageHeadContext value={{ slot, crumb: "Amber" }}>
        <PageHeader title="Albums" breadcrumbs={breadcrumbs} />
      </PageHeadContext>,
    ).container;

  it("moves above the tabs, after the library's name", () => {
    const slot = document.createElement("div");
    const own = at(slot);
    expect([slot.textContent, own.textContent]).toEqual(["Amber / Albums", ""]);
  });

  it("stays in place without tabs, or with a trail", () => {
    const slot = document.createElement("div");
    expect([at(null).textContent, at(slot, ["a", "b"]).querySelector("h1")?.textContent, slot.textContent]).toEqual(["Albums", "Albums", ""]);
  });
});
