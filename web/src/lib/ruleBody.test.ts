import { describe, expect, it } from "vitest";

import { ruleBody, type RuleForm } from "./ruleBody";

const form: RuleForm = {
  id: 3, name: " Stalls ", enabled: true, event: "download_failed", webhook_id: 2,
  category_id: 4, media_type: "music", tag_id: 5, reason: "STALLED", quality_profile_id: 6,
};

describe("ruleBody", () => {
  it("keeps every condition a failure can meet", () => {
    expect(ruleBody(form)).toEqual({
      name: "Stalls", enabled: true, event: "download_failed", webhook_id: 2,
      category_id: 4, media_type: "music", tag_id: 5, reason: "STALLED", quality_profile_id: 6,
    });
  });
  it("drops the reason of an event that has none", () => {
    expect(ruleBody({ ...form, event: "imported" })).toMatchObject({ reason: "", category_id: 4, tag_id: 5 });
  });
  it("drops what a health check does not have", () => {
    expect(ruleBody({ ...form, event: "health_raised", reason: "no_indexer" })).toMatchObject({
      category_id: 0, media_type: "", tag_id: 0, reason: "no_indexer", quality_profile_id: 0,
    });
  });
});
