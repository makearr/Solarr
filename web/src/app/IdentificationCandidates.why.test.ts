import { expect, test } from "vitest";

import { compared } from "./IdentificationCandidates";

test("what was compared is said once per kind, a contradiction winning", () => {
  expect(compared([{ kind: "title", agreement: 1 }, { kind: "date", agreement: 0.5 }])).toEqual([
    { kind: "title", verdict: "agrees" },
    { kind: "date", verdict: "partly" },
  ]);
  expect(compared([{ kind: "title", agreement: 1 }, { kind: "date", agreement: 1 }], "year")).toEqual([
    { kind: "title", verdict: "agrees" },
    { kind: "date", verdict: "differs" },
  ]);
});
