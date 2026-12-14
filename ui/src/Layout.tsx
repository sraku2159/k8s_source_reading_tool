import { Anchor, AppShell, Burger, Group, NavLink, Stack, Text } from "@mantine/core";
import { useDisclosure } from "@mantine/hooks";
import { Fragment, type CSSProperties } from "react";
import { Link, Outlet, useLocation, useMatches } from "react-router";
import { goalTrail } from "./goals";
import { ColorSchemeControl } from "./ui/ColorSchemeControl";
import { goalBarHeight, headerHeight } from "./ui/chrome";

const goalBarStyle: CSSProperties = {
  position: "sticky",
  top: headerHeight,
  zIndex: 2,
  height: goalBarHeight,
  display: "flex",
  flexDirection: "column",
  justifyContent: "center",
  backgroundColor: "var(--mantine-color-body)",
};

/**
 * ゴールの一覧。Lean の証明の画面のように、読み手が今していること（今のゴール）を大きく出し、その外側のゴールを
 * 上に小さく並べる。外側のゴールを押すと、そのゴールのページに戻る。ルートの定義の goal から作る。
 */
export function GoalBar() {
  const goals = goalTrail(useMatches());
  const current = goals.at(-1);
  const outer = goals.slice(0, -1);
  return (
    <nav aria-label="ゴール" style={goalBarStyle}>
      <Text component="div" size="xs" c="dimmed" truncate="end" mih="1.5em">
        {outer.map((g, i) => (
          <Fragment key={g.id}>
            {i > 0 && " › "}
            <Anchor component={Link} to={g.to} viewTransition inherit>
              {g.label}
            </Anchor>
          </Fragment>
        ))}
      </Text>
      {current && (
        <Text component="div" fw={700} size="lg" truncate="end" aria-current="page">
          {current.label}
        </Text>
      )}
    </nav>
  );
}

/** サイドバーのナビに並べるページ。to の下のページを開いているあいだは、その項目を選んでいる形で出す。 */
export const navItems: readonly { to: string; label: string }[] = [
  { to: "/", label: "全体図" },
  { to: "/submit", label: "データの送信" },
  { to: "/traces", label: "トレース" },
  { to: "/snapshots", label: "スナップショット" },
  { to: "/breakpoints", label: "ブレークポイント" },
  { to: "/detailed-functions", label: "詳しく記録する関数" },
];

/**
 * pathname を開いているとき、ナビのどの項目を選んでいる形にするか。最も長く一致する to を選ぶ。全体図（/）は、ほかの
 * どの項目にも当たらないページ（コンポーネントのページなど）で選ぶ。
 */
export function activeNavItem(pathname: string): string {
  const under = (to: string) => pathname === to || pathname.startsWith(`${to}/`);
  return navItems.find((item) => item.to !== "/" && under(item.to))?.to ?? "/";
}

/** すべてのページの外枠。上にヘッダー（右端に画面の色の切り替え）、左にナビ、本文の頭にゴールの一覧を置く。 */
export function Layout() {
  const [opened, { toggle, close }] = useDisclosure();
  const active = activeNavItem(useLocation().pathname);
  return (
    <AppShell
      header={{ height: headerHeight }}
      navbar={{ width: 220, breakpoint: "sm", collapsed: { mobile: !opened } }}
      padding="md"
    >
      <AppShell.Header>
        <Group h="100%" px="md" gap="sm">
          <Burger opened={opened} onClick={toggle} hiddenFrom="sm" size="sm" aria-label="ナビを開く" />
          <Anchor component={Link} to="/" fw={700} c="inherit" underline="never">
            kaidoku-dev
          </Anchor>
          <Group ml="auto" gap="xs">
            <ColorSchemeControl />
          </Group>
        </Group>
      </AppShell.Header>
      <AppShell.Navbar p="xs" component="nav" aria-label="ページ">
        {navItems.map((item) => (
          <NavLink
            key={item.to}
            component={Link}
            to={item.to}
            viewTransition
            label={item.label}
            active={item.to === active}
            aria-current={item.to === active ? "page" : undefined}
            onClick={close}
          />
        ))}
      </AppShell.Navbar>
      <AppShell.Main>
        <Stack gap="sm">
          <GoalBar />
          <Outlet />
        </Stack>
      </AppShell.Main>
    </AppShell>
  );
}
