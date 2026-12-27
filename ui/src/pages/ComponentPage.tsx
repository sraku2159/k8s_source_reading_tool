import { Badge, Group, NativeSelect, Stack, Title } from "@mantine/core";
import { NavLink, Outlet, useLocation, useNavigate, useParams } from "react-router";
import { findState, componentStateLabel } from "../cluster/componentState";
import { useComponentStates } from "../cluster/useComponentStates";
import { UnreadableStates } from "../cluster/UnreadableStates";
import { componentPagePath, componentPages } from "./component/componentPageLinks";
import { BuildFailureAlert } from "./overview/BuildFailureAlert";
import { ProcessFailureAlert } from "./overview/ProcessFailureAlert";
import { UnfinishedStopAlert } from "./overview/UnfinishedStopAlert";
import { stateColor } from "./overview/stateColor";
import { FailureAlert } from "../ui/FailureAlert";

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
          {state ? componentStateLabel(state) : "状態を取得中"}
        </Badge>
        <ComponentSwitch component={component} names={states.map((s) => s.component)} />
      </Group>
      {state?.buildError ? <BuildFailureAlert key={component} name={component} state={state} /> : null}
      {state?.failure ? (
        <ProcessFailureAlert
          key={`process-${component}`}
          name={component}
          failure={state.failure}
          launchArgs={state.launchArgs}
        />
      ) : null}
      <UnfinishedStopAlert state={state} />
      <UnreadableStates states={state ? [state] : []} />
      <FailureAlert failure={error} />
      <SubPageTabs />
      <Outlet />
    </Stack>
  );
}

/**
 * ほかのコンポーネントの、いま開いている子のページ（ソースコード、設定値など）に移る入力。開いているファイルや行は、コンポーネントに
 * よって参照先が違うので引き継がない。
 */
function ComponentSwitch({ component, names }: { component: string; names: readonly string[] }) {
  const navigate = useNavigate();
  const { pathname } = useLocation();
  const base = componentPagePath(component, ".");
  const page = pathname.startsWith(`${base}/`) ? pathname.slice(base.length + 1) : ".";
  return (
    <NativeSelect
      aria-label="コンポーネントを切り替える"
      size="xs"
      value={component}
      onChange={(e) => void navigate(componentPagePath(e.currentTarget.value, page))}
      data={names.includes(component) ? names : [component, ...names]}
    />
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
      {componentPages.map((p) => (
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
