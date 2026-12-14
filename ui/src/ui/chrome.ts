/** ヘッダーの高さ（px）。AppShell と、ヘッダーの下に固定するものの位置に使う。 */
export const headerHeight = 48;

/** ヘッダーの下に固定するゴールの一覧の高さ（px）。その下に固定するもの（トレースの右のステップなど）の位置に使う。 */
export const goalBarHeight = 56;

/** ヘッダーとゴールの一覧の下に固定するものの top。 */
export const belowGoalBar = `calc(${headerHeight + goalBarHeight}px + var(--mantine-spacing-md))`;
