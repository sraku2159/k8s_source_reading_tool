import type { TablerIcon } from "@tabler/icons-react";
import IconAlertTriangle from "@tabler/icons-react/icons/IconAlertTriangle";
import IconArrowBackUp from "@tabler/icons-react/icons/IconArrowBackUp";
import IconArrowBarToDown from "@tabler/icons-react/icons/IconArrowBarToDown";
import IconArrowBarUp from "@tabler/icons-react/icons/IconArrowBarUp";
import IconArrowsDiagonal from "@tabler/icons-react/icons/IconArrowsDiagonal";
import IconArrowsDiagonalMinimize2 from "@tabler/icons-react/icons/IconArrowsDiagonalMinimize2";
import IconArrowDown from "@tabler/icons-react/icons/IconArrowDown";
import IconArrowLeft from "@tabler/icons-react/icons/IconArrowLeft";
import IconArrowRight from "@tabler/icons-react/icons/IconArrowRight";
import IconArrowUp from "@tabler/icons-react/icons/IconArrowUp";
import IconAdjustments from "@tabler/icons-react/icons/IconAdjustments";
import IconArrowsDiff from "@tabler/icons-react/icons/IconArrowsDiff";
import IconArrowsVertical from "@tabler/icons-react/icons/IconArrowsVertical";
import IconCamera from "@tabler/icons-react/icons/IconCamera";
import IconCheck from "@tabler/icons-react/icons/IconCheck";
import IconChevronLeft from "@tabler/icons-react/icons/IconChevronLeft";
import IconChevronRight from "@tabler/icons-react/icons/IconChevronRight";
import IconCircleDot from "@tabler/icons-react/icons/IconCircleDot";
import IconCopy from "@tabler/icons-react/icons/IconCopy";
import IconCopyPlus from "@tabler/icons-react/icons/IconCopyPlus";
import IconDeviceFloppy from "@tabler/icons-react/icons/IconDeviceFloppy";
import IconEye from "@tabler/icons-react/icons/IconEye";
import IconEyeOff from "@tabler/icons-react/icons/IconEyeOff";
import IconFileCode from "@tabler/icons-react/icons/IconFileCode";
import IconFilter from "@tabler/icons-react/icons/IconFilter";
import IconGauge from "@tabler/icons-react/icons/IconGauge";
import IconHammer from "@tabler/icons-react/icons/IconHammer";
import IconHourglass from "@tabler/icons-react/icons/IconHourglass";
import IconInbox from "@tabler/icons-react/icons/IconInbox";
import IconInfoCircle from "@tabler/icons-react/icons/IconInfoCircle";
import IconLayoutColumns from "@tabler/icons-react/icons/IconLayoutColumns";
import IconList from "@tabler/icons-react/icons/IconList";
import IconMaximize from "@tabler/icons-react/icons/IconMaximize";
import IconMinimize from "@tabler/icons-react/icons/IconMinimize";
import IconMinus from "@tabler/icons-react/icons/IconMinus";
import IconPencil from "@tabler/icons-react/icons/IconPencil";
import IconPlayerPlay from "@tabler/icons-react/icons/IconPlayerPlay";
import IconPlayerRecord from "@tabler/icons-react/icons/IconPlayerRecord";
import IconPlayerStop from "@tabler/icons-react/icons/IconPlayerStop";
import IconPlug from "@tabler/icons-react/icons/IconPlug";
import IconPlus from "@tabler/icons-react/icons/IconPlus";
import IconRefresh from "@tabler/icons-react/icons/IconRefresh";
import IconRepeat from "@tabler/icons-react/icons/IconRepeat";
import IconRotateClockwise from "@tabler/icons-react/icons/IconRotateClockwise";
import IconSearchOff from "@tabler/icons-react/icons/IconSearchOff";
import IconSend from "@tabler/icons-react/icons/IconSend";
import IconStack2 from "@tabler/icons-react/icons/IconStack2";
import IconTarget from "@tabler/icons-react/icons/IconTarget";
import IconTrash from "@tabler/icons-react/icons/IconTrash";
import IconWand from "@tabler/icons-react/icons/IconWand";
import IconX from "@tabler/icons-react/icons/IconX";
import IconZoomCode from "@tabler/icons-react/icons/IconZoomCode";

/*
 * 画面で使うアイコンを、意味ごとに1か所で決める（ADR 0022 の「アイコン」）。同じ操作や状態は、どの画面でも同じ
 * アイコンにする。アイコンは1つずつ import し、使う分だけをバンドルに入れる。
 */

/** ボタンの操作のアイコン。 */
export const actionIcons = {
  startRecording: IconPlayerRecord,
  stopRecording: IconPlayerStop,
  takeSnapshot: IconCamera,
  /** 消す（もとに戻せない）。 */
  remove: IconTrash,
  /** 外す（一覧から外すだけで、また足せる）。 */
  detach: IconX,
  add: IconPlus,
  copyAndAdd: IconCopyPlus,
  edit: IconPencil,
  /** 戻す、取り消す。 */
  undo: IconArrowBackUp,
  placeBreakpoint: IconCircleDot,
  resume: IconPlayerPlay,
  recordInDetail: IconZoomCode,
  reload: IconRefresh,
  rebuild: IconHammer,
  save: IconDeviceFloppy,
  newGoal: IconTarget,
  send: IconSend,
  next: IconArrowRight,
  back: IconArrowLeft,
  /** 履歴の前へ、次へ（定義のパネル）。 */
  historyBack: IconChevronLeft,
  historyForward: IconChevronRight,
  compare: IconArrowsDiff,
  show: IconEye,
  hide: IconEyeOff,
  filter: IconFilter,
  copy: IconCopy,
  openFile: IconFileCode,
  /** ゴールを読み始める。 */
  read: IconTarget,
  openInCenter: IconLayoutColumns,
  /** 処理の流れの順で前と次のステップへ（読む画面。ショートカットの K と J の上下にそろえる）。 */
  previousStep: IconArrowUp,
  nextStep: IconArrowDown,
  stepIn: IconArrowBarToDown,
  stepOut: IconArrowBarUp,
  measure: IconGauge,
  scale: IconArrowsVertical,
  showAll: IconList,
  /** トレースからサブゴールを下書きする。 */
  draft: IconWand,
  /** 範囲などを調整する。 */
  adjust: IconAdjustments,
  /** 横のパネルを広げる、元の大きさに戻す。 */
  widen: IconArrowsDiagonal,
  unwiden: IconArrowsDiagonalMinimize2,
  /** ペインを画面いっぱいに広げる、元の大きさに戻す。 */
  fillScreen: IconMaximize,
  leaveFull: IconMinimize,
  /** 文字を大きくする、小さくする。 */
  larger: IconPlus,
  smaller: IconMinus,
} as const satisfies Record<string, TablerIcon>;

/** 開閉のボタンの矢印。閉じていれば右向きで、開くと下向きに回す（DisclosureGlyph）。 */
export const disclosureIcon: TablerIcon = IconChevronRight;

/** バッジのアイコン。 */
export const badgeIcons = {
  done: IconCheck,
  group: IconStack2,
  repeat: IconRepeat,
  unrelated: IconEyeOff,
  snapshot: IconCamera,
  access: IconPlug,
  restart: IconRotateClockwise,
  lost: IconAlertTriangle,
  interrupted: IconPlayerStop,
} as const satisfies Record<string, TablerIcon>;

/** 空の画面の種類。まだ何もない、絞り込みに当てはまるものがない、理由があって出せない、の3つ。 */
export type EmptyKind = "none" | "no-match" | "reason";

export const emptyIcons: Record<EmptyKind, TablerIcon> = {
  none: IconInbox,
  "no-match": IconSearchOff,
  reason: IconInfoCircle,
};

const breakpointStateIcons: Record<string, TablerIcon> = {
  pending: IconHourglass,
  set: IconCheck,
  failed: IconAlertTriangle,
};

/** ブレークポイントの状態のアイコン。知らない状態と空の状態は undefined。 */
export function breakpointStateIcon(state: string): TablerIcon | undefined {
  return Object.hasOwn(breakpointStateIcons, state) ? breakpointStateIcons[state] : undefined;
}
