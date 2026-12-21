import { t, tOr } from "./i18n";

/** A library setting as the server names it: its key, and the catalogue prefix of a media type's own words for it. */
export interface Worded {
  readonly key: string;
  readonly text?: string | undefined;
}

const word = (setting: Worded, part: string, fallback: string): string =>
  tOr(`${setting.text}.${part}`, tOr(`librarySetting.${setting.key}.${part}`, fallback));

export const settingName = (setting: Worded): string => word(setting, "name", setting.key);

export const settingHelp = (setting: Worded): string => word(setting, "help", "");

/** A choice's words; a type words it as its option, the setting itself as its choice, and without either it shows as itself. */
export function choiceLabel(setting: Worded, choice: string): string {
  const own = tOr(`librarySetting.${setting.key}.choice.${choice}`, choice === "" ? t("librarySettings.none") : choice);
  return tOr(`${setting.text}.option.${choice}`, own);
}
