import { Layout } from "./Layout";
import { BreakpointPage } from "./pages/BreakpointPage";
import { CaptureDumpPage } from "./pages/CaptureDumpPage";
import { DetailedFunctionPage } from "./pages/DetailedFunctionPage";
import { ComponentPage } from "./pages/ComponentPage";
import { ComponentSettingsPage } from "./pages/ComponentSettingsPage";
import { OverviewPage } from "./pages/OverviewPage";
import { Section } from "./pages/Section";
import { CodePage } from "./pages/component/CodePage";
import { ProbesPage } from "./pages/probes/ProbesPage";
import { FeatureGatesPage } from "./pages/component/FeatureGatesPage";
import { LogsPage } from "./pages/component/LogsPage";
import { SourcePage } from "./pages/component/SourcePage";
import { SnapshotDumpPage } from "./pages/SnapshotDumpPage";
import { SnapshotListPage } from "./pages/SnapshotListPage";
import { StepPage } from "./pages/StepPage";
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
    crumb: () => "全体図",
    children: [
      { id: "overview", index: true, Component: OverviewPage, crumb: () => "全体図" },
      {
        id: "component",
        path: "components/:component",
        Component: ComponentPage,
        crumb: (p) => p.component ?? "",
        children: [
          {
            id: "component-settings",
            index: true,
            Component: ComponentSettingsPage,
            crumb: () => "設定値",
          },
          {
            id: "component-feature-gates",
            path: "feature-gates",
            Component: FeatureGatesPage,
            crumb: () => "feature gate",
          },
          { id: "component-source", path: "source", Component: SourcePage, crumb: () => "参照先" },
          { id: "component-code", path: "code", Component: CodePage, crumb: () => "ソースコード" },
          { id: "component-probes", path: "probes", Component: ProbesPage, crumb: () => "観測する箇所" },
          { id: "component-logs", path: "logs", Component: LogsPage, crumb: () => "ログ" },
        ],
      },
      { id: "submit", path: "submit", Component: SubmitPage, crumb: () => "データの送信" },
      { id: "breakpoints", path: "breakpoints", Component: BreakpointPage, crumb: () => "ブレークポイント" },
      {
        id: "detailed-functions",
        path: "detailed-functions",
        Component: DetailedFunctionPage,
        crumb: () => "詳しく記録する関数",
      },
      {
        id: "snapshots",
        path: "snapshots",
        Component: Section,
        crumb: () => "スナップショット",
        children: [
          { id: "snapshot-list", index: true, Component: SnapshotListPage, crumb: () => "一覧" },
          // 固定の captures は :snapshotId より優先して一致する。
          {
            id: "capture-dump",
            path: "captures/:captureId",
            Component: CaptureDumpPage,
            crumb: (p) => `関数の入口で取った ${p.captureId ?? ""}`,
          },
          {
            id: "snapshot-dump",
            path: ":snapshotId/:component",
            Component: SnapshotDumpPage,
            crumb: (p) => `${p.snapshotId ?? ""} の ${p.component ?? ""}`,
          },
        ],
      },
      {
        id: "traces",
        path: "traces",
        Component: Section,
        crumb: () => "トレース",
        children: [
          { id: "trace-list", index: true, Component: TraceListPage, crumb: () => "一覧" },
          // 固定のパスは :traceId より優先して一致する（React Router は並べた順ではなく、パスの具体さで選ぶ）。
          { id: "trace-compare", path: "compare", Component: TraceComparePage, crumb: () => "比較" },
          {
            id: "trace",
            path: ":traceId",
            Component: TracePage,
            crumb: (p) => p.traceId ?? "",
            children: [
              {
                id: "step",
                path: "steps/:stepId",
                Component: StepPage,
                crumb: (p) => `ステップ ${p.stepId ?? ""}`,
              },
            ],
          },
        ],
      },
    ],
  },
];
