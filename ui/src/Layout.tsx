import {
  ActionIcon,
  Anchor,
  AppShell,
  Burger,
  Group,
  NavLink,
  Stack,
  Text,
  em,
  getBreakpointValue,
  useMantineColorScheme,
  useMantineTheme,
  type AppShellProps,
  type NavLinkProps,
} from "@mantine/core";
import { useDisclosure, useHotkeys, useMediaQuery } from "@mantine/hooks";
import type { TablerIcon } from "@tabler/icons-react";
import IconCamera from "@tabler/icons-react/icons/IconCamera";
import IconCommand from "@tabler/icons-react/icons/IconCommand";
import IconLayoutSidebarLeftCollapse from "@tabler/icons-react/icons/IconLayoutSidebarLeftCollapse";
import IconLayoutSidebarLeftExpand from "@tabler/icons-react/icons/IconLayoutSidebarLeftExpand";
import IconPlayerPause from "@tabler/icons-react/icons/IconPlayerPause";
import IconRoute from "@tabler/icons-react/icons/IconRoute";
import IconSend from "@tabler/icons-react/icons/IconSend";
import IconTopologyStar3 from "@tabler/icons-react/icons/IconTopologyStar3";
import IconZoomCode from "@tabler/icons-react/icons/IconZoomCode";
import { Fragment, type CSSProperties } from "react";
import { Link, Outlet, useLocation, useMatches, useNavigate } from "react-router";
import { goalTrail } from "./goals";
import { ColorSchemeControl, colorSchemeChoices, isColorScheme } from "./ui/ColorSchemeControl";
import { CommandList } from "./ui/CommandList";
import { PageCommandsProvider, usePageCommandRegistry } from "./ui/PageCommands";
import { buildCommands } from "./ui/commands";
import { useTone } from "./ui/ToneContext";
import { ToneControl } from "./ui/ToneControl";
import { toneIds, tones, type ToneId } from "./ui/tones";
import { goalBarHeight, headerHeight, navRailWidth, navWidth } from "./ui/chrome";
import { useNavCollapsed } from "./ui/navCollapse";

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
      <Text component="div" size="xs" lh={1.3} c="dimmed" truncate="end" mih="1.3em">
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
        <Text component="div" fw={700} size="lg" lh={1.3} truncate="end" aria-current="page">
          {current.label}
        </Text>
      )}
    </nav>
  );
}

/**
 * サイドバーのナビに並べるページ。to の下のページを開いているあいだは、その項目を選んでいる形で出す。icon は
 * メニューを畳んだときにも出すアイコン（@tabler/icons-react、docs/decisions/0022-ui-goal-motion-look.md）。
 */
export const navItems: readonly { to: string; label: string; icon: TablerIcon }[] = [
  { to: "/", label: "全体図", icon: IconTopologyStar3 },
  { to: "/submit", label: "データの送信", icon: IconSend },
  { to: "/traces", label: "トレース", icon: IconRoute },
  { to: "/snapshots", label: "スナップショット", icon: IconCamera },
  { to: "/breakpoints", label: "ブレークポイント", icon: IconPlayerPause },
  { to: "/detailed-functions", label: "詳しく記録する関数", icon: IconZoomCode },
];

/** メニューに項目のない、開発者向けのページ（部品の一覧など）のパス。 */
const devPath = "/dev";

/**
 * pathname を開いているとき、ナビのどの項目を選んでいる形にするか。最も長く一致する to を選ぶ。全体図（/）は、ほかの
 * どの項目にも当たらないページ（コンポーネントのページなど）で選ぶ。開発者向けのページ（/dev 以下）では、どの項目も
 * 選ばない（undefined）。
 */
export function activeNavItem(pathname: string): string | undefined {
  const under = (to: string) => pathname === to || pathname.startsWith(`${to}/`);
  if (under(devPath)) {
    return undefined;
  }
  return navItems.find((item) => item.to !== "/" && under(item.to))?.to ?? "/";
}

/**
 * AppShell の動きの時間を、トークンの動きの時間にそろえる。メニューの幅（motion.css の .kd-shell-navbar）と本文の
 * 左の余白が、同じ時間で動く。
 */
const shellVars: AppShellProps["vars"] = () => ({
  root: { "--app-shell-transition-duration": "var(--kd-motion-transition)" },
});

/** 畳んだメニューの項目。ラベルを出さず、アイコンだけを幅の真ん中に置く。 */
const railLinkStyles: NavLinkProps["styles"] = {
  root: { justifyContent: "center" },
  section: { marginInlineEnd: 0 },
  body: { display: "none" },
};

/**
 * メニューのアイコンの大きさ（px）。広げたときは、ナビの余白 8px と項目の余白 10px の右にアイコンを置く。畳んだときは
 * 項目の余白をなくしてアイコンを真ん中に置くので、アイコンの位置は畳む前とほとんど変わらない（navRailWidth の 56px は
 * 余白 8px の2つ分と、アイコンとそのまわりの選んだ形の背景の分）。
 */
const navIconSize = 20;

const isToneId = (v: string): v is ToneId => toneIds.some((id) => id === v);

/**
 * 操作の一覧を開くボタンと、Cmd+K（Windows と Linux では Ctrl+K）。入力欄で文字を打っているときも開く。
 * Monaco Editor の中では Monaco のキー操作が先に動くことがあるので、ボタンからも開けるようにする。
 */
function CommandListLauncher({ menuCollapsed, toggleMenu }: { menuCollapsed: boolean; toggleMenu: () => void }) {
  const [opened, { open, close, toggle }] = useDisclosure(false);
  const navigate = useNavigate();
  const { setColorScheme } = useMantineColorScheme();
  const { choose } = useTone();
  const page = usePageCommandRegistry();
  useHotkeys([["mod+K", toggle]], []);
  // 開いた時点のページの操作を集める（開くと描き直されるので、ここで読めば今のページの操作になる）。
  const pageCommands = opened ? (page?.commands() ?? []) : [];
  const commands = [
    ...pageCommands,
    ...buildCommands({
      pages: navItems,
      navigate: (to) => void navigate(to, { viewTransition: true }),
      colorSchemes: colorSchemeChoices,
      setColorScheme: (v) => {
        if (isColorScheme(v)) {
          setColorScheme(v);
        }
      },
      tones,
      setTone: (id) => {
        if (isToneId(id)) {
          choose(id);
        }
      },
      menuCollapsed,
      toggleMenu,
    }),
  ];
  return (
    <>
      <ActionIcon
        color="neutral"
        size="md"
        onClick={open}
        aria-label="操作の一覧を開く"
        title="操作の一覧（Cmd+K か Ctrl+K）"
      >
        <IconCommand size={18} stroke={1.6} aria-hidden />
      </ActionIcon>
      <CommandList commands={commands} opened={opened} onClose={close} />
    </>
  );
}

/**
 * すべてのページの外枠。上にヘッダー（左にメニューの開閉、右端に操作の一覧のボタンと、色調と画面の色の切り替え）、左にナビ、本文の頭にゴールの
 * 一覧を置く。広い画面では、ナビをアイコンだけに畳んで本文を広く使える。畳んだかどうかはブラウザに残す。狭い画面では
 * ナビをヘッダーのボタンで開き、ラベルを付けて出す。
 */
export function Layout() {
  const [opened, { toggle, close }] = useDisclosure();
  const [collapsed, toggleCollapsed] = useNavCollapsed();
  const { breakpoints } = useMantineTheme();
  // AppShell と同じく、sm の幅より狭い画面ではナビを上に重ねて出すので、畳まずにラベルを付ける。
  const narrow = useMediaQuery(`(max-width: ${em(getBreakpointValue("sm", breakpoints) - 0.1)})`);
  const railed = collapsed && !narrow;
  const active = activeNavItem(useLocation().pathname);
  const collapseLabel = collapsed ? "メニューを広げる" : "メニューを畳む";
  const CollapseIcon = collapsed ? IconLayoutSidebarLeftExpand : IconLayoutSidebarLeftCollapse;
  return (
    <PageCommandsProvider>
      <AppShell
        header={{ height: headerHeight }}
        navbar={{ width: railed ? navRailWidth : navWidth, breakpoint: "sm", collapsed: { mobile: !opened } }}
        padding="md"
        vars={shellVars}
      >
        <AppShell.Header>
          <Group h="100%" px="md" gap="sm">
            <Burger opened={opened} onClick={toggle} hiddenFrom="sm" size="sm" aria-label="ナビを開く" />
            <ActionIcon
              visibleFrom="sm"
              color="neutral"
              size="md"
              onClick={toggleCollapsed}
              aria-label={collapseLabel}
              aria-expanded={!collapsed}
              aria-controls="kd-nav"
              title={collapseLabel}
            >
              <CollapseIcon size={navIconSize} stroke={1.6} aria-hidden />
            </ActionIcon>
            <Anchor component={Link} to="/" fw={700} c="inherit" underline="never">
              kaidoku-dev
            </Anchor>
            <Group ml="auto" gap="xs">
              <CommandListLauncher menuCollapsed={collapsed} toggleMenu={toggleCollapsed} />
              <ToneControl />
              <ColorSchemeControl />
            </Group>
          </Group>
        </AppShell.Header>
        <AppShell.Navbar
          id="kd-nav"
          className="kd-shell-navbar"
          p={8}
          component="nav"
          aria-label="ページ"
          data-rail={railed || undefined}
        >
          {navItems.map((item) => (
            <NavLink
              key={item.to}
              component={Link}
              to={item.to}
              viewTransition
              px={railed ? 0 : 10}
              noWrap
              leftSection={<item.icon size={navIconSize} stroke={1.6} aria-hidden />}
              label={railed ? undefined : item.label}
              aria-label={railed ? item.label : undefined}
              title={railed ? item.label : undefined}
              styles={railed ? railLinkStyles : undefined}
              active={item.to === active}
              aria-current={item.to === active ? "page" : undefined}
              onClick={close}
            />
          ))}
        </AppShell.Navbar>
        <AppShell.Main className="kd-shell-main">
          <Stack gap="sm">
            <GoalBar />
            <Outlet />
          </Stack>
        </AppShell.Main>
      </AppShell>
    </PageCommandsProvider>
  );
}
