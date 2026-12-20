import { Badge } from "@mantine/core";
import type { ReactNode } from "react";
import { Glyph } from "../../ui/Glyph";
import { badgeIcons } from "../../ui/icons";

/**
 * トレースの記録の状態（完了か記録中か）のバッジ。完了はチェックのアイコンを文字の前に置く。完了したときは、children（完了した時刻など）をバッジのあとに続ける。
 * 記録の状態は aria-label「記録の状態」で読めるようにする。記録中は、文字の前の点をゆっくり明滅させ、まだ記録が
 * 続いていることを見せる（点は飾りなので、読み上げと文字には含めない）。
 */
export function RecordingBadge({ finished, children }: { finished: boolean; children?: ReactNode }) {
  return (
    <span aria-label="記録の状態" style={{ whiteSpace: "nowrap" }}>
      <Badge
        variant="light"
        color={finished ? "success" : "recording"}
        leftSection={
          finished ? (
            <Glyph icon={badgeIcons.done} size="small" />
          ) : (
            <span className="kd-recording-dot" aria-hidden="true" />
          )
        }
      >
        {finished ? "完了" : "記録中"}
      </Badge>
      {finished && children ? <> {children}</> : null}
    </span>
  );
}
