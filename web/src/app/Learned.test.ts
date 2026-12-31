import { describe, expect, it } from "vitest";

import { t } from "@/lib/i18n";

import { ruleSentence } from "./Learned";

describe("ruleSentence", () => {
  it("has a sentence for every kind of rule", () => {
    const rules = [
      { kind: "name", refuses: false }, { kind: "name", refuses: true }, { kind: "pattern", refuses: false },
      { kind: "pattern", refuses: true }, { kind: "provider", refuses: false },
    ] as const;
    for (const rule of rules) {
      const key = ruleSentence(rule);
      expect(t(key, { name: "a", title: "b" })).not.toBe(key);
    }
  });
});
