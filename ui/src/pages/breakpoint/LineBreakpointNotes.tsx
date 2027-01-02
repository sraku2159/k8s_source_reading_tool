import { Alert, Button, Group, Stack, Text } from "@mantine/core";
import { FailureAlert } from "../../ui/FailureAlert";
import { Glyph } from "../../ui/Glyph";
import { actionIcons } from "../../ui/icons";
import type { BreakpointMark } from "./lineBreakpoints";
import type { LineBreakpoints, PressedLine } from "./useLineBreakpoints";

/** 行番号の左をキーボードで操作する方法。editor は読む画面のエディタ、list はスタックから開くコード。 */
export type GutterKeys = "editor" | "list";

const keysText: Record<GutterKeys, string> = {
  editor: "キーボードでは、置きたい行にカーソルを移して F9（Mac では fn と F9）を押します。",
  list: "キーボードでは、行番号の左に Tab で移り、上下の矢印キーで行を選んで Enter を押します。",
};

/**
 * 行番号の左を押すと何ができるかの説明と、押した結果。コードのすぐ上に置く。今止まっている行と、表示しているコードが最後の
 * ビルドと違うことも出す。
 */
export function LineBreakpointNotes({ breakpoints, keys }: { breakpoints: LineBreakpoints; keys: GutterKeys }) {
  const { component, marks, blocked, loading, pressed, failure, differs, dirty } = breakpoints;
  if (blocked) {
    return (
      <FailureAlert failure={{ ...blocked, text: `行番号の左からは、ブレークポイントを置けません。${blocked.text}` }} />
    );
  }
  if (loading) {
    return (
      <Text size="xs" c="dimmed">
        行番号の左で操作するブレークポイントを読み込んでいます。読み込みが終わると、行を押して置けます。
      </Text>
    );
  }
  const stopped = marks.filter((m) => m.kind === "stopped" && m.line !== pressed?.line);
  return (
    <Stack gap={4} role="group" aria-label="行番号の左のブレークポイント">
      <Text size="xs" c="dimmed">
        行番号の左を押すと、その行で {component} を止めるブレークポイントを置けます。もう一度押すと外れます。
        {keysText[keys]}
        止まっているあいだ、{component} は応答しません。
        {differs
          ? `表示しているソースには、${component} を最後にビルドしたソースと違う所があります。最後にビルドしたソースの同じ関数から、押した行と同じ中身の行を探して置きます。`
          : null}
        {dirty ? "コミットしていない変更のある作業ツリーをビルドしたので、止まる行がずれることがあります。" : null}
      </Text>
      {stopped.map((m) => (
        <Text key={m.line} size="sm" role="status">
          {m.line} 行目: {m.text}。
        </Text>
      ))}
      {failure ? (
        <FailureAlert failure={failure} />
      ) : pressed ? (
        <PressedNote pressed={pressed} mark={marks.find((m) => m.line === pressed.line)} breakpoints={breakpoints} />
      ) : null}
    </Stack>
  );
}

/** 押した行の結果。置いたあとの状態（準備中、止まらない、起動したあとの失敗）が変われば、それに合わせる。 */
function PressedNote({
  pressed,
  mark,
  breakpoints: { component, stopped },
}: {
  pressed: PressedLine;
  mark: BreakpointMark | undefined;
  breakpoints: LineBreakpoints;
}) {
  const where = `${pressed.line} 行目${pressed.builtLine === undefined ? "" : `（最後のビルドでは ${pressed.builtLine} 行目）`}`;
  switch (pressed.done) {
    case "working":
      return (
        <Text size="sm" role="status">
          {where}: ブレークポイントの操作の応答を待っています。
        </Text>
      );
    case "refused":
      return (
        <Alert color="warning" role="status">
          {where}: {pressed.reason}
        </Alert>
      );
    case "cleared":
      return (
        <Text size="sm" role="status">
          {where}: ブレークポイントを外しました。
          {stopped
            ? `${component} は、ほかのブレークポイントがあるので、まだ止まっています。「ブレークポイント」のタブかページで「続ける」を押すと、実行を再開します。`
            : null}
        </Text>
      );
    case "placed":
      // 横のパネルなどで外したら、置いたことの通知も消す。
      if (!mark) {
        return null;
      }
      return mark.kind !== "set" && mark.kind !== "stopped" ? (
        <Alert color={mark.kind === "pending" ? "info" : "warning"} role="status">
          {where}: {mark.text}。
        </Alert>
      ) : (
        <Text size="sm" role="status">
          {where}: {mark.text}。
        </Text>
      );
    case "failed":
      return null;
  }
}

/**
 * 行 line に置く、外すボタンと、その行の状態。行の周辺情報（LineDetails）に出す。行番号の左を押すのと同じことを、ボタンでもできる
 * ようにする。
 */
export function LineBreakpointButton({ breakpoints, line }: { breakpoints: LineBreakpoints; line: number }) {
  const { component, marks, toggle, refusal, blocked, loading, pressed } = breakpoints;
  const mark = marks.find((m) => m.line === line);
  const refused = refusal(line);
  return (
    <Group gap="xs">
      <Button
        leftSection={<Glyph icon={mark ? actionIcons.detach : actionIcons.placeBreakpoint} size="small" />}
        size="compact-sm"
        variant="default"
        disabled={blocked !== undefined || refused !== undefined || loading || pressed?.done === "working"}
        onClick={() => toggle(line)}
      >
        {mark ? `${line} 行目のブレークポイントを外す` : `${line} 行目にブレークポイントを置く`}
      </Button>
      <Text size="xs" c="dimmed" style={{ flex: "1 1 16em" }}>
        {mark ? `${mark.text}。` : (refused ?? `処理がこの行を通ると、${component} が止まります。`)}
      </Text>
    </Group>
  );
}

/** ビルドし直すと指す行が変わるブレークポイントがあることの通知。書き換えをビルドする前に出す。 */
export function ShiftedBreakpointsNote({ lines }: { lines: readonly number[] }) {
  return lines.length === 0 ? null : (
    <Alert color="warning" role="note">
      このファイルの、最後のビルドで {lines.join("、")}{" "}
      行目に置いたブレークポイントは、ビルドし直したあとも同じ番号の行に置かれます。書き換えで行の番号が変わったので、別の行で止まります。ビルドし直したあとに、止めたい行に置き直してください。
    </Alert>
  );
}
