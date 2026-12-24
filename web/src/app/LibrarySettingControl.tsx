import { choiceLabel, settingName } from "@/lib/settingWords";
import { inputStyle } from "@/ui/form";

import type { Definition } from "./librarySettingsForm";
import { Switch } from "./SettingsCard";

/** The control of one registry setting: a switch, a number, a choice, a list or a text. */
export function LibrarySettingControl({ definition, value, onChange }: { definition: Definition; value: unknown; onChange: (value: unknown) => void }) {
  if (definition.kind === "bool") return <Switch label={settingName(definition)} checked={value === true} onChange={onChange} />;
  if (definition.kind === "int" && definition.choices && definition.choices.length > 0) {
    // A value set elsewhere that is not among those offered is still shown.
    const current = String(value ?? definition.default);
    const offered = definition.choices.includes(current) ? definition.choices : [...definition.choices, current];
    return (
      <select aria-label={settingName(definition)} value={current} onChange={(event) => onChange(Number(event.target.value))} className={inputStyle}>
        {offered.map((choice) => (
          <option key={choice} value={choice}>
            {choiceLabel(definition, choice)}
          </option>
        ))}
      </select>
    );
  }
  if (definition.kind === "int") {
    return (
      <input
        type="number"
        aria-label={settingName(definition)}
        min={definition.min}
        max={definition.max}
        value={typeof value === "number" ? value : 0}
        onChange={(event) => onChange(Math.trunc(Number(event.target.value) || 0))}
        className={`${inputStyle} w-28`}
      />
    );
  }
  if (definition.choices && definition.choices.length > 0) {
    return (
      <select aria-label={settingName(definition)} value={String(value ?? "")} onChange={(event) => onChange(event.target.value)} className={inputStyle}>
        {definition.choices.map((choice) => (
          <option key={choice} value={choice}>
            {choiceLabel(definition, choice)}
          </option>
        ))}
      </select>
    );
  }
  if (definition.kind === "string_list") {
    return (
      <input
        aria-label={settingName(definition)}
        value={Array.isArray(value) ? value.join(",") : ""}
        onChange={(event) => onChange(event.target.value === "" ? [] : event.target.value.split(","))}
        className={`${inputStyle} w-44 font-mono`}
      />
    );
  }
  return <input aria-label={settingName(definition)} value={String(value ?? "")} onChange={(event) => onChange(event.target.value)} className={`${inputStyle} w-64`} />;
}
