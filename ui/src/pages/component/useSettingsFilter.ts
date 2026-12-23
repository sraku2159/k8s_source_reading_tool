import { useState } from "react";
import { initialFilter, type SettingsFilter } from "./settingsFilter";

/** 設定値か feature gate の表の、今の絞り込みと、その一部を変える操作。 */
export interface FilterState {
  filter: SettingsFilter;
  change: (patch: Partial<SettingsFilter>) => void;
}

/** 表の絞り込みの状態。最初はデフォルトから変えたものだけを出す。 */
export function useSettingsFilter(): FilterState {
  const [filter, setFilter] = useState<SettingsFilter>(initialFilter);
  return { filter, change: (patch) => setFilter((f) => ({ ...f, ...patch })) };
}
