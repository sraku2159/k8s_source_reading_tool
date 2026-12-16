import { createContext, useContext } from "react";
import { defaultToneId, type ToneId } from "./tones";

/** 今の色調と、選び直す関数。UiProvider が置く。 */
export type ToneChoice = { tone: ToneId; choose: (id: ToneId) => void };

/** UiProvider の外（部品だけのテストなど）では、デフォルトの色調のまま選び直せない。 */
export const ToneContext = createContext<ToneChoice>({ tone: defaultToneId, choose: () => {} });

/** 今の色調と、選び直す関数。 */
export function useTone(): ToneChoice {
  return useContext(ToneContext);
}
