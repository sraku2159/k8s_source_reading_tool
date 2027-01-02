import { Layout } from "./Layout";
import { BreakpointPage } from "./pages/BreakpointPage";
import { CaptureDumpPage } from "./pages/CaptureDumpPage";
import { DetailedFunctionPage } from "./pages/DetailedFunctionPage";
import { DevComponentsRoute } from "./pages/dev/DevComponentsRoute";
import { DiskPage } from "./pages/disk/DiskPage";
import { FeaturesPage } from "./pages/features/FeaturesPage";
import { GoalListPage } from "./pages/GoalListPage";
import { GoalPage } from "./pages/GoalPage";
import { ComponentPage } from "./pages/ComponentPage";
import { ComponentSettingsPage } from "./pages/ComponentSettingsPage";
import { OverviewPage } from "./pages/OverviewPage";
import { ReadPage } from "./pages/ReadPage";
import { Section } from "./pages/Section";
import { CodePage } from "./pages/component/CodePage";
import { EditsPage } from "./pages/component/EditsPage";
import { ProbesPage } from "./pages/probes/ProbesPage";
import { FeatureGatesPage } from "./pages/component/FeatureGatesPage";
import { LogsPage } from "./pages/component/LogsPage";
import { SourcePage } from "./pages/component/SourcePage";
import { SnapshotDumpPage } from "./pages/SnapshotDumpPage";
import { SnapshotListPage } from "./pages/SnapshotListPage";
import { StepPage } from "./pages/StepPage";
import { ToolSettingsPage } from "./pages/settings/ToolSettingsPage";
import { SubmitPage } from "./pages/submit/SubmitPage";
import { TraceComparePage } from "./pages/TraceComparePage";
import { TraceListPage } from "./pages/TraceListPage";
import { TracePage } from "./pages/TracePage";
import type { PageRoute } from "./routing";

/**
 * ルーティングのツリー。一覧のページから詳細のページへ下りていく形にする
 * （全体図、コンポーネント、設定値の順。トレースの一覧、トレース、ステップの順）。データの送信は全体図の下に置く。
 * ページを足すときは、ページの部品を pages/ に足し、ここに定義を1つ足す。
 */
export const routes: PageRoute[] = [
  {
    id: "root",
    path: "/",
    Component: Layout,
    goal: () => "クラスタの様子を見る",
    children: [
      { id: "overview", index: true, Component: OverviewPage, goal: () => "クラスタの様子を見る" },
      {
        id: "component",
        path: "components/:component",
        Component: ComponentPage,
        goal: (p) => `${p.component ?? ""} を調べる`,
        children: [
          {
            id: "component-settings",
            index: true,
            Component: ComponentSettingsPage,
            goal: () => "設定値を見る",
          },
          {
            id: "component-feature-gates",
            path: "feature-gates",
            Component: FeatureGatesPage,
            goal: () => "feature gate を見る",
          },
          { id: "component-source", path: "source", Component: SourcePage, goal: () => "参照先を見る" },
          { id: "component-code", path: "code", Component: CodePage, goal: () => "ソースコードを読む" },
          { id: "component-edits", path: "edits", Component: EditsPage, goal: () => "書き換えのバージョンを見る" },
          { id: "component-probes", path: "probes", Component: ProbesPage, goal: () => "観測する箇所を選ぶ" },
          { id: "component-logs", path: "logs", Component: LogsPage, goal: () => "ログを読む" },
        ],
      },
      {
        id: "goals",
        path: "goals",
        Component: Section,
        goal: () => "ゴールを選ぶ",
        children: [
          { id: "goal-list", index: true, Component: GoalListPage, goal: () => "ゴールを選ぶ" },
          { id: "goal", path: ":goalId", Component: GoalPage, goal: (p) => `ゴール ${p.goalId ?? ""} を進める` },
        ],
      },
      { id: "features", path: "features", Component: FeaturesPage, goal: () => "使える機能を確かめる" },
      { id: "disk", path: "disk", Component: DiskPage, goal: () => "ディスクの使用量を見る" },
      { id: "tool-settings", path: "settings", Component: ToolSettingsPage, goal: () => "ツールの設定を変える" },
      { id: "submit", path: "submit", Component: SubmitPage, goal: () => "データを送る" },
      { id: "breakpoints", path: "breakpoints", Component: BreakpointPage, goal: () => "ブレークポイントを置く" },
      {
        id: "detailed-functions",
        path: "detailed-functions",
        Component: DetailedFunctionPage,
        goal: () => "詳しく記録する関数を選ぶ",
      },
      {
        id: "snapshots",
        path: "snapshots",
        Component: Section,
        goal: () => "スナップショットを選ぶ",
        children: [
          { id: "snapshot-list", index: true, Component: SnapshotListPage, goal: () => "スナップショットを選ぶ" },
          // 固定の captures は :snapshotId より優先して一致する。
          {
            id: "capture-dump",
            path: "captures/:captureId",
            Component: CaptureDumpPage,
            goal: (p) => `関数の入口で取ったスナップショット ${p.captureId ?? ""} を見る`,
          },
          {
            id: "snapshot-dump",
            path: ":snapshotId/:component",
            Component: SnapshotDumpPage,
            goal: (p) => `スナップショット ${p.snapshotId ?? ""} の ${p.component ?? ""} を見る`,
          },
        ],
      },
      {
        id: "traces",
        path: "traces",
        Component: Section,
        goal: () => "読むトレースを選ぶ",
        children: [
          { id: "trace-list", index: true, Component: TraceListPage, goal: () => "読むトレースを選ぶ" },
          // 固定のパスは :traceId より優先して一致する（React Router は並べた順ではなく、パスの具体さで選ぶ）。
          { id: "trace-compare", path: "compare", Component: TraceComparePage, goal: () => "2つのトレースを比べる" },
          {
            id: "trace",
            path: ":traceId",
            Component: TracePage,
            goal: (p) => `トレース ${p.traceId ?? ""} を読む`,
            children: [
              {
                id: "step",
                path: "steps/:stepId",
                Component: StepPage,
                goal: (p) => `ID ${p.stepId ?? ""} のステップを調べる`,
              },
            ],
          },
          // 読む画面は、トレースのページの中ではなく、画面の幅をすべて使う（docs/decisions/0023-goal-driven-reading.md）。
          {
            id: "read",
            path: ":traceId/read/:stepId",
            Component: ReadPage,
            goal: (p) => `ID ${p.stepId ?? ""} のステップを読む`,
          },
        ],
      },
      // 開発者が部品の見え方を確かめるページ。ナビ（navMenu.ts の navItems）には出さず、URL を開いて見る。
      {
        id: "dev-components",
        path: "dev/components",
        Component: DevComponentsRoute,
        goal: () => "部品の一覧を見る",
      },
    ],
  },
];
