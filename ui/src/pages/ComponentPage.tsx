import { Alert, Anchor, Badge, Group, Stack, Title } from "@mantine/core";
import { Link, NavLink, Outlet, useParams } from "react-router";
import { findState, stateLabel } from "../cluster/componentState";
import { useComponentStates } from "../cluster/useComponentStates";
import { stateColor } from "./overview/stateColor";

/** コンポーネントの子のページ。to は ComponentPage からの相対の URL。end は、子の URL で選んだ形にしないもの。 */
const subPages: readonly { to: string; label: string; end?: boolean }[] = [
  { to: ".", label: "設定値", end: true },
  { to: "feature-gates", label: "feature gate" },
  { to: "source", label: "参照先" },
  { to: "code", label: "ソースコード" },
  { to: "probes", label: "観測する箇所" },
  { to: "logs", label: "ログ" },
];

/** コンポーネントの詳細。今の状態と、子のページ（設定値、feature gate、参照先など）への移動を出し、子のページを表示する。 */
export function ComponentPage() {
  const { component = "" } = useParams();
  const { states, error } = useComponentStates();
  const state = findState(states, component);
  return (
    <Stack component="section" gap="md">
      <Group gap="sm" align="center">
        {/* ページの見出しは h1 のまま、見た目の大きさだけを h2 にそろえる。 */}
        <Title order={1} size="h2" style={{ overflowWrap: "anywhere" }}>
          {component}
        </Title>
        <Badge variant="light" color={stateColor(state?.state)} aria-label="状態">
          {state ? stateLabel(state.state) : "状態を取得中"}
        </Badge>
      </Group>
      {state?.buildError ? (
        <Alert color="danger" aria-label="ビルドの失敗">
          ビルドに失敗しました: {state.buildError}{" "}
          <Anchor component={Link} to="logs?kind=build" inherit>
            ビルドのログを見る
          </Anchor>
        </Alert>
      ) : null}
      {error ? <Alert color="danger">状態を読めませんでした: {error}</Alert> : null}
      <SubPageTabs />
      <Outlet />
    </Stack>
  );
}

/**
 * 子のページを切り替えるタブ。URL で子のページを決めるので、タブはリンクにし（Tabs の role="tab" ではなく）、開いている
 * ページに aria-current="page" を付ける（NavLink が付ける）。
 */
function SubPageTabs() {
  return (
    <nav
      aria-label="コンポーネントのページ"
      style={{
        display: "flex",
        flexWrap: "wrap",
        borderBottom: "1px solid var(--mantine-color-default-border)",
      }}
    >
      {subPages.map((p) => (
        <NavLink key={p.to} to={p.to} end={p.end} style={tabStyle}>
          {p.label}
        </NavLink>
      ))}
    </nav>
  );
}

/** タブの見た目。開いているページは下線と太字で示す。 */
function tabStyle({ isActive }: { isActive: boolean }) {
  return {
    padding: "6px 12px",
    marginBottom: -1,
    fontSize: "var(--mantine-font-size-sm)",
    fontWeight: isActive ? 600 : 400,
    color: isActive ? "var(--mantine-color-text)" : "var(--mantine-color-dimmed)",
    textDecoration: "none",
    borderBottom: `2px solid ${isActive ? "var(--mantine-primary-color-filled)" : "transparent"}`,
  };
}
