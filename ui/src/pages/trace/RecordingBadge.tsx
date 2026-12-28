import { Badge } from "@mantine/core";
import type { ReactNode } from "react";
import type { Result, SubmitFailure } from "../../gen/trace/v1/trace_pb";
import { Glyph } from "../../ui/Glyph";
import { badgeIcons } from "../../ui/icons";

/**
 * トレースの記録の状態。interrupted は、記録しているバックエンドが止まったか、トレースを保存できなくなって、
 * 途中で終わったこと。submit-failed と start-failed は、記録は終わったが、記録を始めた送信か、記録した起動の操作が失敗したこと。
 */
export type RecordingState = "recording" | "finished" | "interrupted" | "submit-failed" | "start-failed";

/** 記録の状態を決めるのに使う項目。トレースの結果（Result）は失敗の理由を、一覧の要約（TraceSummary）は失敗したかだけを持つ。 */
type Outcome = Pick<Result, "interrupted"> & {
  submitFailure?: Partial<SubmitFailure>;
  submitFailed?: boolean;
  startError?: string;
  startFailed?: boolean;
};

/**
 * 完了したときに決まる結果 result から、記録の状態を決める。結果がなければ記録中。left は、記録は終わったのに、結果を保存し終えて
 * いないこと（ディスクの空きがないなど）で、途中で終わったものとする。
 */
export function recordingStateOf(result: Outcome | undefined, left = false): RecordingState {
  if (result === undefined) {
    return left ? "interrupted" : "recording";
  }
  if (result.interrupted) {
    return "interrupted";
  }
  if (result.submitFailure || result.submitFailed) {
    return "submit-failed";
  }
  return result.startError || result.startFailed ? "start-failed" : "finished";
}

const looks = {
  recording: { label: "記録中", color: "recording", icon: <span className="kd-recording-dot" aria-hidden="true" /> },
  finished: { label: "完了", color: "success", icon: <Glyph icon={badgeIcons.done} size="small" /> },
  interrupted: { label: "途中で終了", color: "warning", icon: <Glyph icon={badgeIcons.interrupted} size="small" /> },
  "submit-failed": { label: "送信に失敗", color: "danger", icon: <Glyph icon={badgeIcons.lost} size="small" /> },
  "start-failed": { label: "起動に失敗", color: "danger", icon: <Glyph icon={badgeIcons.lost} size="small" /> },
} as const;

/**
 * トレースの記録の状態のバッジ。記録中のほかは、アイコンを文字の前に置き、children（終わった時刻など）をバッジのあとに続ける。
 * 記録の状態は aria-label「記録の状態」で読めるようにする。記録中は、文字の前の点をゆっくり明滅させ、まだ記録が
 * 続いていることを見せる（点は飾りなので、読み上げと文字には含めない）。
 */
export function RecordingBadge({ state, children }: { state: RecordingState; children?: ReactNode }) {
  const { label, color, icon } = looks[state];
  return (
    <span aria-label="記録の状態" style={{ whiteSpace: "nowrap" }}>
      <Badge variant="light" color={color} leftSection={icon}>
        {label}
      </Badge>
      {state !== "recording" && children ? <> {children}</> : null}
    </span>
  );
}
