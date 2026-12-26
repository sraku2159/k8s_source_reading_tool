import { SimpleGrid, Stack, Text, Title, useComputedColorScheme } from "@mantine/core";
import type { CSSProperties } from "react";
import { goalBarHeight, headerHeight } from "../../ui/chrome";
import { ThemeScope } from "../../ui/ThemeScope";
import type { DesignTokens } from "../../ui/tokens";
import { useDesignTokens } from "../../ui/useDesignTokens";
import { gallerySections } from "./gallerySections";

/** 並べる画面の色。列ごとに1つ。 */
const schemes = [
  { colorScheme: "light", label: "明るい色" },
  { colorScheme: "dark", label: "暗い色" },
] as const;

/** 列は画面の高さに収め、はみ出す分は列の中でスクロールする。 */
const columnStyle: CSSProperties = {
  maxHeight: `calc(100dvh - ${headerHeight + goalBarHeight}px - 6rem)`,
  overflowY: "auto",
  padding: "var(--mantine-spacing-sm)",
  border: "1px solid var(--mantine-color-default-border)",
  borderRadius: "var(--mantine-radius-default)",
};

/** 部品の一覧。gallerySections のセクションを上から順に並べる。今の範囲のテーマと画面の色で描く。 */
function Gallery() {
  return (
    <Stack gap="lg">
      {gallerySections.map(({ title, Content }) => (
        <section key={title} aria-label={title}>
          <Title order={2} size="h4" mb="xs">
            {title}
          </Title>
          <Content />
        </section>
      ))}
    </Stack>
  );
}

/**
 * 部品の一覧のページ（/dev/components）。同じ一覧を、tokens のテーマの明るい色と暗い色で横に並べる（狭い画面では縦に並べる）。
 * ナビには出さない開発者向けのページで、トークンやテーマを変えたときに、すべての部品の見え方を一度に確かめる。
 * 各列は ThemeScope で、ページ全体とは別のテーマと画面の色にする。tokens を渡さないときは、ヘッダーで選んだ
 * 色調のトークンで描く。
 */
export function ComponentGalleryPage({ tokens: given }: { tokens?: DesignTokens }) {
  const current = useDesignTokens();
  const tokens = given ?? current;
  const pageScheme = useComputedColorScheme("light");
  return (
    <Stack gap="sm">
      <Text size="sm">
        同じ部品を明るい色と暗い色で並べる。トークンやテーマを変えたら、ここで見え方を確かめる。ヘッダーで色調を選ぶと、その色調で並べる。
      </Text>
      {pageScheme === "dark" && (
        <Text size="sm" c="dimmed">
          画面の色が暗いときは、明るい色の列でも、入力の背景や縁の色など一部が暗い色で出る。正しく比べるときは、ヘッダーで画面の色を明るいにする。
        </Text>
      )}
      <SimpleGrid cols={{ base: 1, md: 2 }} spacing="sm">
        {schemes.map((s) => (
          <ThemeScope
            key={s.colorScheme}
            tokens={tokens}
            colorScheme={s.colorScheme}
            label={s.label}
            style={columnStyle}
          >
            <Gallery />
          </ThemeScope>
        ))}
      </SimpleGrid>
    </Stack>
  );
}
