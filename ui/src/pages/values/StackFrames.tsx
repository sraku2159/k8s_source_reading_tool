import { Box, Button, Code, Group, Text, UnstyledButton } from "@mantine/core";
import { useEffect, useRef, type CSSProperties } from "react";
import type { Frame, FrameValues } from "../../gen/common/v1/common_pb";
import { Glyph } from "../../ui/Glyph";
import { actionIcons } from "../../ui/icons";
import { FrameSource } from "../source/FrameSource";
import { functionParts, shortFunction } from "../../api/functionName";
import { hasFrameContent } from "../trace/stepValues";
import type { StackViewControls } from "./useStackViews";
import { FrameVariables, type LoadValue } from "./ValueTree";
import "./variables.css";

/** フレームの関数の短い名前。名前が分からないときはそう書く。 */
export function frameName(frame: Pick<Frame, "function"> | undefined): string {
  return shortFunction(frame?.function ?? "") || "（名前の分からない関数）";
}

/** フレームの関数と位置の1行（関数は短い名前で、完全な名前は title に出す）。 */
export function FramePosition({ frame }: { frame: Frame | undefined }) {
  return (
    <>
      <Code fw={600} title={frame?.function} style={{ overflowWrap: "anywhere" }}>
        {frameName(frame)}
      </Code>
      {frame?.file ? (
        <Text span size="xs" c="dimmed" ff="monospace" style={{ overflowWrap: "anywhere" }}>
          {` ${frame.file}:${frame.line}`}
        </Text>
      ) : null}
    </>
  );
}

/**
 * 選んだ関数のコードを出す場所。
 *
 * - inline: 関数の下に、ボタンで開くコードを出す。component が分からなければ出さない
 * - main: 画面の本文に出す。関数を選ぶと本文のコードも替わる（onSelect を受けた側が替える）。shown は、選んでいる関数の
 *   コードが今本文に出ているか
 */
export type FrameCode = { place: "inline"; component?: string } | { place: "main"; shown: boolean };

/**
 * 変数の入ったスタック。frames は止まった（観測した）関数から呼び出し元へ順に並び、1つの関数を1行で出す。選んだ関数
 * （selected）だけ、その引数とローカル変数を下に開く。values は frames と同じ順の各フレームの変数で、まだ読めていなければ
 * undefined。関数を選ぶと onSelect を呼ぶ。選んでいる関数をもう一度選んだときも呼ぶ（本文のコードを出し直せるように）。
 */
export function StackFrames({
  label,
  frames,
  values,
  selected,
  onSelect,
  code,
  controls,
  load,
}: {
  label: string;
  frames: readonly Frame[];
  values: readonly FrameValues[] | undefined;
  selected: number;
  onSelect: (index: number) => void;
  code: FrameCode;
  controls: StackViewControls;
  load?: LoadValue;
}) {
  const list = useRef<HTMLOListElement>(null);
  const last = useRef(selected);
  // 前に選んでいた関数の変数を閉じると行がずれるので、選んだ関数の行が見えるところまで動かす。
  useEffect(() => {
    if (last.current !== selected) {
      last.current = selected;
      list.current?.children[selected]?.firstElementChild?.scrollIntoView({ block: "nearest" });
    }
  }, [selected]);
  const row = (index: number) => {
    const button = list.current?.children[index]?.firstElementChild;
    return button instanceof HTMLElement ? button : undefined;
  };
  // 「この関数のコードを表示する」のボタンは押すと消えるので、キーボードの位置を関数の行に移す。
  const show = (index: number) => {
    onSelect(index);
    row(index)?.focus();
  };
  return (
    <ol ref={list} aria-label={label} style={listStyle}>
      {frames.map((frame, i) => {
        const frameValues = values?.[i];
        const empty = values !== undefined && !(frameValues && hasFrameContent(frameValues));
        return (
          <li key={i} style={frameStyle} aria-current={i === selected || undefined}>
            <FrameRow frame={frame} empty={empty} selected={i === selected} onSelect={() => onSelect(i)} />
            {i === selected ? (
              <Box px="xs" pb="xs">
                <FrameCodeLine frame={frame} code={code} onShow={() => show(i)} />
                {empty ? (
                  <Text size="sm" c="dimmed">
                    この関数には、出せる引数とローカル変数がありません。
                  </Text>
                ) : null}
                {frameValues && !empty ? (
                  <FrameVariables values={frameValues} path={i.toString()} controls={controls} load={load} />
                ) : null}
              </Box>
            ) : null}
          </li>
        );
      })}
    </ol>
  );
}

const listStyle: CSSProperties = { listStyle: "none", margin: 0, padding: 0 };

const frameStyle: CSSProperties = { borderBottom: "1px solid var(--mantine-color-default-border)" };

/**
 * 関数の1行。関数の名前、パッケージとレシーバー、ファイルの名前と行。はみ出す分は「…」にし、全部は選んだときに下と title に
 * 出す。スタックには同じレシーバーの関数が並ぶので、狭くても見分けられるよう、関数の名前を先に出す。
 */
function FrameRow({
  frame,
  empty,
  selected,
  onSelect,
}: {
  frame: Frame;
  empty: boolean;
  selected: boolean;
  onSelect: () => void;
}) {
  const name = frameName(frame);
  const parts = functionParts(name);
  return (
    <UnstyledButton
      className="kd-frame-row"
      aria-expanded={selected}
      aria-label={empty ? `${name}（変数なし）` : `${name} の引数とローカル変数`}
      title={frame.function}
      onClick={onSelect}
    >
      <Text span inherit fw={600} className="kd-cut">
        {parts.name}
      </Text>{" "}
      <Text span inherit c="dimmed" className="kd-cut" style={{ flex: "1 1 0" }}>
        {parts.owner}
      </Text>{" "}
      {empty ? (
        <Text span inherit c="dimmed" style={{ flexShrink: 0 }}>
          変数なし
        </Text>
      ) : null}
      {frame.file ? (
        <Text span inherit c="dimmed" className="kd-cut" style={{ maxWidth: "45%" }}>
          {`${frame.file.slice(frame.file.lastIndexOf("/") + 1)}:${frame.line}`}
        </Text>
      ) : null}
    </UnstyledButton>
  );
}

/** 選んだ関数の位置と、コードの出し方。 */
function FrameCodeLine({ frame, code, onShow }: { frame: Frame; code: FrameCode; onShow: () => void }) {
  return (
    <Box py={4}>
      <FramePosition frame={frame} />
      {code.place === "inline" ? (
        <FrameSource component={code.component} name={frameName(frame)} file={frame.file} line={frame.line} />
      ) : null}
      {code.place === "main" && frame.file !== "" ? (
        <Group gap="xs" mt={2}>
          {code.shown ? (
            <Text size="xs" c="dimmed">
              この関数のコードを表示しています。
            </Text>
          ) : (
            <Button
              size="compact-xs"
              variant="light"
              leftSection={<Glyph icon={actionIcons.openInCenter} size="small" />}
              onClick={onShow}
            >
              この関数のコードを表示する
            </Button>
          )}
        </Group>
      ) : null}
    </Box>
  );
}
