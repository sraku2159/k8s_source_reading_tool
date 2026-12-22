import type { TablerIcon } from "@tabler/icons-react";
import IconDatabase from "@tabler/icons-react/icons/IconDatabase";
import IconListCheck from "@tabler/icons-react/icons/IconListCheck";
import IconRoute from "@tabler/icons-react/icons/IconRoute";
import IconSend from "@tabler/icons-react/icons/IconSend";
import IconTarget from "@tabler/icons-react/icons/IconTarget";
import IconTopologyStar3 from "@tabler/icons-react/icons/IconTopologyStar3";
import IconZoomCode from "@tabler/icons-react/icons/IconZoomCode";

/*
 * 左のメニューの中身。メニューは「ゴール」と「クラスタ」の2つに分ける（docs/decisions/0023-goal-driven-reading.md の6）。
 * どの項目を選んでいる形にするか、クラスタのページから戻るゴールをどれにするかは純粋な関数にし、Layout は描くだけにする。
 */

/** メニューのまとまり。goal はゴールを立てて読むページ、cluster はクラスタそのものを見るページ。 */
export type NavArea = "goal" | "cluster";

/** メニューの項目1つ。to の下のページを開いているあいだは、その項目を選んでいる形で出す。icon は畳んだときにも出す。 */
export interface NavItem {
  to: string;
  label: string;
  icon: TablerIcon;
}

/** メニューのまとまり1つ。label はまとまりの見出し。 */
export interface NavGroup {
  area: NavArea;
  label: string;
  items: readonly NavItem[];
}

/**
 * メニューの2つのまとまり。ブレークポイントとスナップショットは、ゴールのページと読む画面の横のパネルから使うので、
 * メニューには並べない（goalPathsWithoutItem）。詳しく記録する関数は、横のパネルから使えるようになるまで「ゴール」の
 * まとまりに並べる。コンポーネントの設定と観測する箇所は全体図の下のページにある。
 */
export const navGroups: readonly NavGroup[] = [
  {
    area: "goal",
    label: "ゴール",
    items: [
      { to: "/goals", label: "ゴールの一覧", icon: IconTarget },
      { to: "/submit", label: "データの送信", icon: IconSend },
      { to: "/traces", label: "トレース", icon: IconRoute },
      { to: "/detailed-functions", label: "詳しく記録する関数", icon: IconZoomCode },
    ],
  },
  {
    area: "cluster",
    label: "クラスタ",
    items: [
      { to: "/", label: "全体図", icon: IconTopologyStar3 },
      { to: "/features", label: "使える機能", icon: IconListCheck },
      { to: "/disk", label: "ディスク", icon: IconDatabase },
    ],
  },
];

/** メニューのすべての項目。まとまりの順に並べる。 */
export const navItems: readonly NavItem[] = navGroups.flatMap((g) => g.items);

/** メニューに項目のない、開発者向けのページ（部品の一覧など）のパス。 */
const devPath = "/dev";

/**
 * メニューに項目のない、ゴールのまとまりのページのパス。ブレークポイントとスナップショットは横のパネルから使い、
 * ページ（スナップショットのダンプなど）は横のパネルのリンクから開く。
 */
const goalPathsWithoutItem: readonly string[] = ["/breakpoints", "/snapshots"];

/** pathname が to のページか、その下のページか。 */
const isUnder = (pathname: string, to: string) => pathname === to || pathname.startsWith(`${to}/`);

/** pathname が、メニューに項目のないゴールのまとまりのページか。 */
const isGoalPageWithoutItem = (pathname: string) => goalPathsWithoutItem.some((to) => isUnder(pathname, to));

/**
 * pathname を開いているとき、ナビのどの項目を選んでいる形にするか。最も長く一致する to を選ぶ。全体図（/）は、ほかの
 * どの項目にも当たらないページ（コンポーネントのページなど）で選ぶ。開発者向けのページ（/dev 以下）と、メニューに
 * 項目のないゴールのまとまりのページ（/breakpoints、/snapshots 以下）では、どの項目も選ばない（undefined）。
 */
export function activeNavItem(pathname: string): string | undefined {
  if (isUnder(pathname, devPath) || isGoalPageWithoutItem(pathname)) {
    return undefined;
  }
  return navItems.find((item) => item.to !== "/" && isUnder(pathname, item.to))?.to ?? "/";
}

/**
 * pathname を開いているとき、メニューのどちらのまとまりにいるか。メニューに項目のないゴールのまとまりのページは
 * ゴールにいる。開発者向けのページではどちらでもない（undefined）。
 */
export function navAreaOf(pathname: string): NavArea | undefined {
  if (isGoalPageWithoutItem(pathname)) {
    return "goal";
  }
  const active = activeNavItem(pathname);
  return navGroups.find((g) => g.items.some((item) => item.to === active))?.area;
}

/** クラスタのページから戻るゴール。to は開いていた URL（クエリと # を含む）、label はそのときのゴールの文。 */
export interface ReturnGoal {
  to: string;
  label: string;
}

/**
 * 次に戻るゴール。ゴールのまとまりのページを開いたら、そのページを戻るゴールにする。ほかのページでは、前に開いていた
 * ゴールのままにする。前と同じ中身のときは、前のもの（同じ参照）を返す。
 */
export function nextReturnGoal(
  prev: ReturnGoal | undefined,
  pathname: string,
  here: ReturnGoal,
): ReturnGoal | undefined {
  if (navAreaOf(pathname) !== "goal") {
    return prev;
  }
  return prev?.to === here.to && prev.label === here.label ? prev : here;
}
