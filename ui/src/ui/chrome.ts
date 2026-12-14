/** ヘッダーの高さ（px）。AppShell と、ヘッダーの下に固定するものの位置に使う。 */
export const headerHeight = 48;

/**
 * ヘッダーの下に固定するゴールの一覧の高さ（px）。その下に固定するもの（トレースの右のステップ、読む画面の高さなど）の
 * 位置に使う。外側のゴールの1行（xs）と今のゴールの1行（lg）が、行の高さを詰めて収まる高さにする。
 */
export const goalBarHeight = 44;

/** ヘッダーとゴールの一覧の下に固定するものの top。 */
export const belowGoalBar = `calc(${headerHeight + goalBarHeight}px + var(--mantine-spacing-md))`;

/** 左のメニューを広げたときの幅（px）。 */
export const navWidth = 220;

/** 左のメニューをアイコンだけに畳んだときの幅（px）。 */
export const navRailWidth = 56;
