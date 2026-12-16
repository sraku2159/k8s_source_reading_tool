import { MantineProvider, type MantineColorSchemeManager, type MantineThemeOverride } from "@mantine/core";
import { useId, useMemo, type CSSProperties, type ReactNode } from "react";
import { cssVariablesResolver, themeFromTokens } from "./theme";
import type { DesignTokens } from "./tokens";

/** 画面の色を残さない manager。範囲の中の画面の色は forceColorScheme で決め、ブラウザの保存（localStorage）に触れない。 */
const noStorage: MantineColorSchemeManager = {
  get: (defaultValue) => defaultValue,
  set: () => {},
  subscribe: () => {},
  unsubscribe: () => {},
  clear: () => {},
};

/** Mantine が画面の色を書き込む要素。範囲の要素には JSX で書くので、Mantine には書かせない。 */
const noRootElement = () => undefined;

/** 範囲のテーマ。ポータルで出す部品（Modal、Tooltip）も、body ではなく範囲の要素の中に出す。 */
function scopedTheme(tokens: DesignTokens, selector: string): MantineThemeOverride {
  const theme = themeFromTokens(tokens);
  return { ...theme, components: { ...theme.components, Portal: { defaultProps: { target: selector } } } };
}

const scopeStyle: CSSProperties = {
  backgroundColor: "var(--mantine-color-body)",
  color: "var(--mantine-color-text)",
  fontFamily: "var(--mantine-font-family)",
};

/**
 * 子を、tokens のテーマと colorScheme の画面の色で描く範囲。ページ全体のテーマと画面の色は変えない。
 * 部品の一覧（/dev/components）が、同じ部品を明るい色と暗い色で並べるのに使う。
 *
 * Mantine 9 の CSS 変数は `<cssVariablesSelector>[data-mantine-color-scheme="dark"]` の形で出るので、入れ子の
 * MantineProvider の cssVariablesSelector を範囲の要素の属性にし、その要素に data-mantine-color-scheme を置く。
 * 色の役割、背景、文字、枠の CSS 変数は、近い祖先の値が勝つので、範囲の中ではこの範囲の値になる。getRootElement は
 * 何も返さないようにして、入れ子の Provider がページの html の data-mantine-color-scheme を書き換えないようにする。
 *
 * 限界: Mantine の部品の CSS の一部（入力の背景、hover の色など）は CSS 変数ではなく
 * `:where([data-mantine-color-scheme='dark']) .部品` の形の祖先の属性で決まり、暗い色の規則が後に書かれている。
 * そのため、ページの画面の色が暗いときは、明るい色の範囲の中でもこれらは暗い色の見た目になる。ページが明るい色の
 * ときは、どちらの範囲も正しく出る。パネル、浮かぶもの、表の背景と線、Code の背景は surfaces.css が CSS 変数で
 * 上書きするので、どちらの範囲でも正しく出る。明るい色の範囲の Alert の本文も surfaces.css で黒にする。
 */
export function ThemeScope({
  tokens,
  colorScheme,
  label,
  style,
  children,
}: {
  tokens: DesignTokens;
  colorScheme: "light" | "dark";
  /** 範囲の読み上げの名前。 */
  label: string;
  style?: CSSProperties;
  children: ReactNode;
}) {
  const id = useId();
  const selector = `[data-kd-theme-scope="${id}"]`;
  const theme = useMemo(() => scopedTheme(tokens, selector), [tokens, selector]);
  return (
    <MantineProvider
      theme={theme}
      cssVariablesResolver={cssVariablesResolver}
      cssVariablesSelector={selector}
      forceColorScheme={colorScheme}
      colorSchemeManager={noStorage}
      getRootElement={noRootElement}
      withGlobalClasses={false}
    >
      <div
        role="region"
        aria-label={label}
        data-kd-theme-scope={id}
        data-mantine-color-scheme={colorScheme}
        style={{ ...scopeStyle, ...style }}
      >
        {children}
      </div>
    </MantineProvider>
  );
}
