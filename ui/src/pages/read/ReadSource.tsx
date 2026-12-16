import { Alert, Box, Button, Group, Stack, Switch, Text } from "@mantine/core";
import { useState, type CSSProperties } from "react";
import type { OpenSourceResponse, SourceLink } from "../../gen/ui/v1/ui_pb";
import { Loading } from "../component/Loading";
import { LineDetails } from "../source/LineDetails";
import { outsideRepositoryNote } from "../source/source";
import { SourceHeading } from "../source/SourceHeading";
import { NavigationResult, SelectedIdentifier } from "../source/SourceNavigation";
import { useSourcePage } from "../source/useSourcePage";
import { useSourceNavigation, type SourceSelection } from "../source/useSourceNavigation";
import {
  canGoBack,
  currentLocation,
  loadWrap,
  sameSelection,
  saveWrap,
  type LocationStack,
  type SourceLocation,
  type WrapStorage,
} from "./sourceReading";
import { isChanged } from "./sourceEdit";
import { SourceView } from "./SourceView";

/** 読む画面の真ん中のソースが受け取るもの。 */
export interface ReadSourceProps {
  component: string;
  /** 開いた位置の並び。最後の位置を出す。 */
  stack: LocationStack;
  /** 「前の位置に戻る」を押したとき。 */
  onBack: () => void;
  wrap: boolean;
  onWrap: (wrap: boolean) => void;
  /** 定義、実装、呼び出し元の位置を開くとき。読む画面では、横のパネルの「定義」タブに開く。 */
  onOpen: (link: SourceLink) => void;
}

/**
 * 読む画面の真ん中のソース。component を最後にビルドした参照先の、stack の最後の位置のファイルをエディタで色付きで
 * 出し、その行に色を付けて真ん中に出す。識別子から定義、実装、呼び出し元を探し、選んだ位置は onOpen に渡す。
 * 並びに2つ以上あれば「前の位置に戻る」を出す。真ん中のパネルの残りの高さいっぱいに広がる（親は高さの決まった縦の
 * flex にする）。
 */
export function ReadSource({ component, stack, onBack, wrap, onWrap, onOpen }: ReadSourceProps) {
  const current = currentLocation(stack);
  return (
    <Stack gap="xs" style={fillStyle}>
      {canGoBack(stack) ? (
        <Group>
          <Button variant="default" onClick={onBack}>
            ← 前の位置に戻る
          </Button>
        </Group>
      ) : null}
      <SourceAt
        key={`${stack.length}\n${current.file}\n${current.line}`}
        place="center"
        component={component}
        location={current}
        wrap={wrap}
        onWrap={onWrap}
        onOpen={onOpen}
      />
    </Stack>
  );
}

/** 縦の flex の中で、残りの高さいっぱいに広がる。中身が縮められるよう、いちばん小さい高さを 0 にする。 */
const fillStyle: CSSProperties = { flex: "1 1 auto", minHeight: 0 };

/** エディタの部分。残りの高さを取り、狭いときでもこの高さは残す。 */
const editorStyle: CSSProperties = { flex: "1 1 0", minHeight: "16rem", position: "relative" };

/** エディタの下の部分（選んだ識別子、探した結果、行の周辺情報）。エディタを広く取るため、高さを抑えてスクロールする。 */
const belowStyle: CSSProperties = { flex: "0 1 auto", maxHeight: "40%", overflow: "auto" };

/** ソースを出す場所。center は真ん中、side は横のパネルの「定義」タブ。 */
export type SourcePlace = "center" | "side";

interface SourceAtProps {
  place: SourcePlace;
  component: string;
  location: SourceLocation;
  wrap: boolean;
  /** 折り返しの切り替え。渡さなければ、切り替えのスイッチを出さない。 */
  onWrap?: (wrap: boolean) => void;
  onOpen: (link: SourceLink) => void;
}

/**
 * 1つの位置のソース。位置ごとに key で作り直す。真ん中（center）では行の周辺情報も出す。横のパネル（side）は幅が
 * 狭いので、見出しとエディタと識別子から探す部分だけを出す。
 */
export function SourceAt({ component, location, ...rest }: SourceAtProps) {
  const page = useSourcePage(component, location.file, location.line);
  switch (page.state) {
    case "loading":
      return <Loading>ソースコードを読んでいます。</Loading>;
    case "failed":
      return <Alert color="danger">{page.message}</Alert>;
    case "outside":
      return <Text size="sm">{outsideRepositoryNote}</Text>;
    case "loaded":
      return <SourceBody component={component} page={page.page} {...rest} />;
  }
}

interface SourceBodyProps extends Omit<SourceAtProps, "location"> {
  page: OpenSourceResponse;
}

function SourceBody({ place, component, page, wrap, onWrap, onOpen }: SourceBodyProps) {
  const target = Number(page.line);
  const [selection, setSelection] = useState<SourceSelection>();
  const { nav, find, reset } = useSourceNavigation(component, page.path, onOpen);
  // 書き換えは真ん中だけでできる。draft は書き換えたあとの中身。取り消すときは、エディタを作り直して元の中身に戻す。
  const canEdit = place === "center";
  const [editing, setEditing] = useState(false);
  const [draft, setDraft] = useState<string>();
  const [discards, setDiscards] = useState(0);
  const changed = isChanged(page.content, draft);
  const discard = () => {
    setDraft(undefined);
    setDiscards((n) => n + 1);
  };

  // 別の識別子を選んだら、前の識別子で探した結果を消す。
  const select = (next: SourceSelection) => {
    if (!sameSelection(selection, next)) {
      setSelection(next);
      reset();
    }
  };
  const jumpToDefinition = (next: SourceSelection) => {
    select(next);
    find("definition", next);
  };

  // 周辺情報を出す行。識別子を選んだらその行、まだなら開いた行。
  const detailLine = selection?.line ?? target;
  return (
    <>
      <SourceHeading component={component} page={page} />
      {onWrap || canEdit ? (
        <Group justify="flex-end">
          {canEdit ? (
            <Switch
              label="ソースを書き換える"
              checked={editing}
              onChange={(event) => setEditing(event.currentTarget.checked)}
            />
          ) : null}
          {onWrap ? (
            <Switch label="長い行を折り返す" checked={wrap} onChange={(event) => onWrap(event.currentTarget.checked)} />
          ) : null}
        </Group>
      ) : null}
      {changed ? (
        <Group role="group" aria-label="書き換え" gap="xs" justify="space-between" wrap="nowrap">
          <Text size="sm">{changedNote}</Text>
          <Button variant="default" size="xs" onClick={discard}>
            書き換えを取り消す
          </Button>
        </Group>
      ) : null}
      <Box style={editorStyle}>
        <SourceView
          key={discards}
          path={page.path}
          content={page.content}
          line={target}
          wrap={wrap}
          editable={canEdit && editing}
          onChange={setDraft}
          onSelect={select}
          onDefinition={jumpToDefinition}
        />
      </Box>
      <Stack gap="xs" style={belowStyle}>
        {selection ? (
          <SelectedIdentifier
            selection={selection}
            disabled={nav.state === "loading"}
            onFind={(kind) => find(kind, selection)}
          />
        ) : (
          <Text size="sm" c="dimmed">
            {identifierHints[place]}
          </Text>
        )}
        <NavigationResult nav={nav} onOpen={onOpen} />
        {place === "center" ? (
          <LineDetails key={detailLine} component={component} path={page.path} line={detailLine} />
        ) : null}
      </Stack>
    </>
  );
}

/** 書き換えたときの説明。 */
const changedNote =
  "書き換えた中身はまだこの画面にしかありません。ほかの位置に移ると消えます。定義や呼び出し元はビルドしたソースで探します。";

/** まだ識別子を選んでいないときの説明。 */
const identifierHints: Record<SourcePlace, string> = {
  center:
    "識別子にカーソルを置くと、定義、実装、呼び出し元を探せます。その行の周辺情報も出します。Cmd（Mac）か Ctrl を押しながら識別子をクリックすると、横のパネルの「定義」タブに定義を開きます。",
  side: "識別子にカーソルを置くと、定義、実装、呼び出し元を探せます。Cmd（Mac）か Ctrl を押しながら識別子をクリックすると、このタブに次の定義を開きます。",
};

/** ブラウザの localStorage。使えない設定のブラウザでは undefined。 */
function browserStorage(): WrapStorage | undefined {
  try {
    return typeof window === "undefined" ? undefined : window.localStorage;
  } catch {
    return undefined;
  }
}

/** 長い行を折り返すか。切り替えたら localStorage に覚え、次に読む画面を開いたときも同じにする。 */
export function useWrapPreference(): [boolean, (wrap: boolean) => void] {
  const [wrap, setWrap] = useState(() => loadWrap(browserStorage()));
  const change = (next: boolean) => {
    setWrap(next);
    saveWrap(browserStorage(), next);
  };
  return [wrap, change];
}
