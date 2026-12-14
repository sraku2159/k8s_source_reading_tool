import { Badge } from "@mantine/core";
import type { ReactNode } from "react";

/**
 * トレースの記録の状態（完了か記録中か）のバッジ。完了したときは、children（完了した時刻など）をバッジのあとに続ける。
 * 記録の状態は aria-label「記録の状態」で読めるようにする。
 */
export function RecordingBadge({ finished, children }: { finished: boolean; children?: ReactNode }) {
  return (
    <span aria-label="記録の状態" style={{ whiteSpace: "nowrap" }}>
      <Badge variant="light" color={finished ? "green" : "yellow"}>
        {finished ? "完了" : "記録中"}
      </Badge>
      {finished && children ? <> {children}</> : null}
    </span>
  );
}
