import { Anchor, AppShell, Breadcrumbs as Trail, Burger, Group, NavLink, Stack, Text } from "@mantine/core";
import { useDisclosure } from "@mantine/hooks";
import { Link, Outlet, useLocation, useMatches, type Params } from "react-router";
import { ColorSchemeControl } from "./ui/ColorSchemeControl";

interface CrumbHandle {
  crumb: (params: Params) => string;
}

function hasCrumb(handle: unknown): handle is CrumbHandle {
  return typeof (handle as CrumbHandle | undefined)?.crumb === "function";
}

/** パンくず。表示しているページまでの経路を、ルートの定義の crumb で並べる。 */
export function Breadcrumbs() {
  const matches = useMatches().filter((m) => hasCrumb(m.handle));
  // index のルートは親と同じ URL なので、同じ URL のうち最後のものだけを出す。
  const crumbs = matches.filter((m, i) => matches[i + 1]?.pathname !== m.pathname);
  return (
    <nav aria-label="パンくず">
      <Trail component="ol" separator="/" separatorMargin={6} m={0} p={0} style={{ listStyle: "none" }}>
        {crumbs.map((m, i) => {
          const label = (m.handle as CrumbHandle).crumb(m.params);
          return (
            <Text component="li" key={m.id} size="sm">
              {i === crumbs.length - 1 ? (
                <span aria-current="page">{label}</span>
              ) : (
                <Anchor component={Link} to={m.pathname} inherit>
                  {label}
                </Anchor>
              )}
            </Text>
          );
        })}
      </Trail>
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

/** すべてのページの外枠。上にヘッダー（右端に画面の色の切り替え）、左にナビ、本文の頭にパンくずを置く。 */
export function Layout() {
  const [opened, { toggle, close }] = useDisclosure();
  const active = activeNavItem(useLocation().pathname);
  return (
    <AppShell
      header={{ height: 48 }}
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
            label={item.label}
            active={item.to === active}
            aria-current={item.to === active ? "page" : undefined}
            onClick={close}
          />
        ))}
      </AppShell.Navbar>
      <AppShell.Main>
        <Stack gap="sm">
          <Breadcrumbs />
          <Outlet />
        </Stack>
      </AppShell.Main>
    </AppShell>
  );
}
