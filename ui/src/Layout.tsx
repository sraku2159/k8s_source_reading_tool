import {
  ActionIcon,
  Anchor,
  AppShell,
  Burger,
  Divider,
  Group,
  NavLink,
  Stack,
  Text,
  useMantineColorScheme,
  type AppShellProps,
  type NavLinkProps,
} from "@mantine/core";
import { useDisclosure, useHotkeys } from "@mantine/hooks";
import IconArrowBackUp from "@tabler/icons-react/icons/IconArrowBackUp";
import IconCommand from "@tabler/icons-react/icons/IconCommand";
import IconLayoutSidebarLeftCollapse from "@tabler/icons-react/icons/IconLayoutSidebarLeftCollapse";
import IconLayoutSidebarLeftExpand from "@tabler/icons-react/icons/IconLayoutSidebarLeftExpand";
import type { TablerIcon } from "@tabler/icons-react";
import { Fragment, useState, type CSSProperties } from "react";
import { Link, Outlet, useLocation, useMatches, useNavigate } from "react-router";
import { goalTrail } from "./goals";
import { BreakpointsProvider } from "./pages/breakpoint/BreakpointsProvider";
import { CurrentGoalProvider } from "./pages/goal/CurrentGoal";
import { CurrentGoalBar, LeaveNoticeAlert } from "./pages/goal/CurrentGoalBar";
import { goalUrl } from "./pages/goal/goals";
import { activeNavItem, navAreaOf, navGroups, navItems, nextReturnGoal, type ReturnGoal } from "./navMenu";
import { ColorSchemeControl, colorSchemeChoices, isColorScheme } from "./ui/ColorSchemeControl";
import { CommandList } from "./ui/CommandList";
import { PageCommandsProvider, usePageCommandRegistry } from "./ui/PageCommands";
import { PageGoalProvider, usePageGoalValue } from "./ui/PageGoal";
import { buildCommands } from "./ui/commands";
import { useTone } from "./ui/ToneContext";
import { ToneControl } from "./ui/ToneControl";
import { toneIds, tones, type ToneId } from "./ui/tones";
import { goalBarHeight, headerHeight, navRailWidth, navWidth } from "./ui/chrome";
import { useNavCollapsed } from "./ui/navCollapse";
import { useNarrowScreen } from "./ui/useNarrowScreen";

const goalBarStyle: CSSProperties = {
  position: "sticky",
  top: headerHeight,
  zIndex: 2,
  height: goalBarHeight,
  display: "flex",
  alignItems: "center",
  gap: "var(--mantine-spacing-sm)",
  backgroundColor: "var(--mantine-color-body)",
};

/**
 * ゴールの一覧。Lean の証明の画面のように、読み手が今していること（今のゴール）を大きく出し、その外側のゴールを
 * 上に小さく並べる。外側のゴールを押すと、そのゴールのページに戻る。ルートの定義の goal から作る。
 * ページが保存したゴールを渡したとき（usePageGoal）は、上の行の先頭に「ゴール: 〜 / サブゴール: 〜」を出し、押すと
 * そのゴールのページに戻る（docs/decisions/0023-goal-driven-reading.md の 1）。右には、ブレークポイントと観測する箇所を
 * 決めている「読んでいるゴール」と、それをやめるボタンを出す（CurrentGoalBar）。
 */
export function GoalBar() {
  const goals = goalTrail(useMatches());
  const saved = usePageGoalValue();
  const current = goals.at(-1);
  const outer = goals.slice(0, -1);
  return (
    <nav aria-label="ゴール" style={goalBarStyle}>
      <div style={{ flex: "1 1 0", minWidth: 0 }}>
        <Text component="div" size="xs" lh={1.3} c="dimmed" truncate="end" mih="1.3em">
          {saved && (
            <Anchor component={Link} to={goalUrl(saved.goalId)} viewTransition inherit aria-label="開いているゴール">
              ゴール: {saved.title}
              {saved.subgoal !== undefined && ` / サブゴール: ${saved.subgoal}`}
            </Anchor>
          )}
          {outer.map((g, i) => (
            <Fragment key={g.id}>
              {(i > 0 || saved) && " › "}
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
      </div>
      <CurrentGoalBar />
    </nav>
  );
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
 * 操作の一覧を開くボタンと、Cmd+K（Windows と Linux では Ctrl+K）。入力フィールドで文字を打っているときも開く。
 * Monaco Editor の中では Monaco のキー操作が先に動くことがあるので、ボタンからも開けるようにする。
 */
function CommandListLauncher({
  menuCollapsed,
  toggleMenu,
  returnGoal,
}: {
  menuCollapsed: boolean;
  toggleMenu: () => void;
  returnGoal: ReturnGoal | undefined;
}) {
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
      returnGoal,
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

/** 畳んだメニューの、まとまりの間の線。 */
const railDividerStyle: CSSProperties = { marginBlock: 8 };

/**
 * クラスタのページを開くまで開いていたゴール。ゴールのまとまりのページを開くたびに、そのページの URL と今のゴールの文を
 * 覚える。クラスタのページを開いているあいだだけ返し、ゴールのページでは undefined（今いるページに戻る必要はない）。
 */
function useReturnGoal(pathname: string, to: string): ReturnGoal | undefined {
  const label = goalTrail(useMatches()).at(-1)?.label ?? "";
  const [remembered, setRemembered] = useState<ReturnGoal | undefined>(undefined);
  const next = nextReturnGoal(remembered, pathname, { to, label });
  if (next !== remembered) {
    // 描く途中で前の描画の値から次の値を決める（React の「前の描画の情報を残す」形）。
    setRemembered(next);
  }
  return navAreaOf(pathname) === "cluster" ? next : undefined;
}

/** メニューの項目1つ。畳んだときはラベルを出さず、名前（aria-label）とマウスを重ねたときの説明（title）で同じラベルを持つ。 */
function MenuLink({
  to,
  label,
  description,
  name,
  icon: Icon,
  railed,
  active,
  onClick,
}: {
  to: string;
  label: string;
  description?: string;
  name?: string;
  icon: TablerIcon;
  railed: boolean;
  active: boolean;
  onClick: () => void;
}) {
  const accessibleName = name ?? (railed ? label : undefined);
  return (
    <NavLink
      component={Link}
      to={to}
      viewTransition
      px={railed ? 0 : 10}
      noWrap
      leftSection={<Icon size={navIconSize} stroke={1.6} aria-hidden />}
      label={railed ? undefined : label}
      description={railed ? undefined : description}
      aria-label={accessibleName}
      title={railed ? (name ?? label) : undefined}
      styles={railed ? railLinkStyles : undefined}
      active={active}
      aria-current={active ? "page" : undefined}
      onClick={onClick}
    />
  );
}

/**
 * 左のメニュー。「ゴール」と「クラスタ」の2つのまとまりに分ける（docs/decisions/0023-goal-driven-reading.md の6）。
 * 広げたときはまとまりの見出しを出し、畳んだときはまとまりの間に線を引く。クラスタのページでは、ゴールのまとまりの
 * 頭に、開いていたゴールに戻るリンクを出す。
 */
function NavMenu({
  railed,
  active,
  returnGoal,
  onNavigate,
}: {
  railed: boolean;
  active: string | undefined;
  returnGoal: ReturnGoal | undefined;
  onNavigate: () => void;
}) {
  return navGroups.map((group, i) => (
    <div key={group.area} role="group" aria-label={group.label}>
      {railed ? (
        i > 0 && <Divider style={railDividerStyle} />
      ) : (
        <Text size="xs" fw={600} c="dimmed" px={10} pt={i > 0 ? "md" : 4} pb={4} aria-hidden>
          {group.label}
        </Text>
      )}
      {group.area === "goal" && returnGoal && (
        <MenuLink
          to={returnGoal.to}
          label="ゴールに戻る"
          description={returnGoal.label}
          name={`「${returnGoal.label}」に戻る`}
          icon={IconArrowBackUp}
          railed={railed}
          active={false}
          onClick={onNavigate}
        />
      )}
      {group.items.map((item) => (
        <MenuLink
          key={item.to}
          to={item.to}
          label={item.label}
          icon={item.icon}
          railed={railed}
          active={item.to === active}
          onClick={onNavigate}
        />
      ))}
    </div>
  ));
}

/**
 * すべてのページの外枠。上にヘッダー（左にメニューの開閉、右端に操作の一覧のボタンと、色調と画面の色の切り替え）、左にナビ、本文の頭にゴールの
 * 一覧を置く。広い画面では、ナビをアイコンだけに畳んで本文を広く使える。畳んだかどうかはブラウザに残す。狭い画面では
 * ナビをヘッダーのボタンで開き、ラベルを付けて出す。色調と画面の色の切り替えも、ナビの中に出す。
 */
export function Layout() {
  const [opened, { toggle, close }] = useDisclosure();
  const [collapsed, toggleCollapsed] = useNavCollapsed();
  // 狭い画面ではナビを上に重ねて出すので、畳まずにラベルを付ける。
  const narrow = useNarrowScreen();
  const railed = collapsed && !narrow;
  const location = useLocation();
  const active = activeNavItem(location.pathname);
  const backTo = useReturnGoal(location.pathname, `${location.pathname}${location.search}${location.hash}`);
  const collapseLabel = collapsed ? "メニューを広げる" : "メニューを畳む";
  // 狭い画面では、ヘッダーの1行に入りきらず、折り返して下のゴールの一覧に重なるので、メニューの中に出す。
  const lookControls = (
    <>
      <ToneControl />
      <ColorSchemeControl />
    </>
  );
  const CollapseIcon = collapsed ? IconLayoutSidebarLeftExpand : IconLayoutSidebarLeftCollapse;
  return (
    <PageCommandsProvider>
      <PageGoalProvider>
        <CurrentGoalProvider pathname={location.pathname}>
          <BreakpointsProvider>
            <AppShell
              header={{ height: headerHeight }}
              navbar={{ width: railed ? navRailWidth : navWidth, breakpoint: "sm", collapsed: { mobile: !opened } }}
              padding="md"
              vars={shellVars}
            >
              <AppShell.Header>
                <Group h="100%" px="md" gap="sm" wrap="nowrap">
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
                  <Group ml="auto" gap="xs" wrap="nowrap">
                    <CommandListLauncher menuCollapsed={collapsed} toggleMenu={toggleCollapsed} returnGoal={backTo} />
                    {narrow ? null : lookControls}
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
                <NavMenu railed={railed} active={active} returnGoal={backTo} onNavigate={close} />
                {narrow ? (
                  <Stack component="section" aria-label="画面の見た目" gap="xs" px={10} pt="md" align="flex-start">
                    {lookControls}
                  </Stack>
                ) : null}
              </AppShell.Navbar>
              <AppShell.Main className="kd-shell-main">
                <Stack gap="sm">
                  <GoalBar />
                  <LeaveNoticeAlert />
                  <Outlet />
                </Stack>
              </AppShell.Main>
            </AppShell>
          </BreakpointsProvider>
        </CurrentGoalProvider>
      </PageGoalProvider>
    </PageCommandsProvider>
  );
}
