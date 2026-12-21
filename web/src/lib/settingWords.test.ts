import { describe, expect, it } from "vitest";

import { choiceLabel, settingHelp, settingName } from "./settingWords";

describe("the words of a library setting", () => {
  it("are the media type's when it has its own", () => {
    const setting = { key: "files.change_file_date", text: "fileSetting.music.change_file_date" };
    expect(settingName(setting)).toBe("Change File Date");
    expect(choiceLabel(setting, "release_date")).toBe("Album Release Date");
  });

  it("are the setting's own otherwise", () => {
    const setting = { key: "files.propers_repacks" };
    expect(settingName(setting)).toBe("Propers and Repacks");
    expect(settingHelp(setting)).toContain("proper or repack");
    expect(choiceLabel(setting, "do_not_prefer")).toBe("Do not Prefer");
  });

  it("fall back to the choice itself", () => {
    expect(choiceLabel({ key: "acquisition.preferred_protocol" }, "usenet")).toBe("usenet");
    expect(choiceLabel({ key: "acquisition.preferred_protocol" }, "")).toBe("None");
  });
});
