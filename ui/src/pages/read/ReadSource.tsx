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
  popLocation,
  pushLink,
  sameSelection,
  saveWrap,
  startStack,
  type SourceLocation,
  type WrapStorage,
} from "./sourceReading";
import { SourceView } from "./SourceView";

/**
 * 読む画面の真ん中のソース。component を最後にビルドした参照先の file をエディタで色付きで出し、line に色を付けて
 * 真ん中に出す。識別子から定義、実装、呼び出し元を探せ、開いたら「前の位置に戻る」で前の位置に戻れる。
 * 真ん中のパネルの残りの高さいっぱいに広がる（親は高さの決まった縦の flex にする）。
 */
export function ReadSource({ component, file, line }: { component: string; file: string; line: number }) {
  const [stack, setStack] = useState(() => startStack({ file, line }));
  const [wrap, setWrap] = useWrapPreference();
  const current = currentLocation(stack);
  return (
    <Stack gap="xs" style={fillStyle}>
      {canGoBack(stack) ? (
        <Group>
          <Button variant="default" onClick={() => setStack(popLocation)}>
            ← 前の位置に戻る
          </Button>
        </Group>
      ) : null}
      <SourceAt
        key={`${stack.length}\n${current.file}\n${current.line}`}
        component={component}
        location={current}
        wrap={wrap}
        onWrap={setWrap}
        onOpen={(link) => setStack((s) => pushLink(s, link))}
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

interface SourceAtProps {
  component: string;
  location: SourceLocation;
  wrap: boolean;
  onWrap: (wrap: boolean) => void;
  onOpen: (link: SourceLink) => void;
}

/** 1つの位置のソース。位置ごとに key で作り直す。 */
function SourceAt({ component, location, ...rest }: SourceAtProps) {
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

function SourceBody({ component, page, wrap, onWrap, onOpen }: SourceBodyProps) {
  const target = Number(page.line);
  const [selection, setSelection] = useState<SourceSelection>();
  const { nav, find, reset } = useSourceNavigation(component, page.path, onOpen);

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
      <Group justify="flex-end">
        <Switch label="長い行を折り返す" checked={wrap} onChange={(event) => onWrap(event.currentTarget.checked)} />
      </Group>
      <Box style={editorStyle}>
        <SourceView
          path={page.path}
          content={page.content}
          line={target}
          wrap={wrap}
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
            識別子にカーソルを置くと、定義へジャンプしたり、実装や呼び出し元の一覧を出したりできます。その行の周辺情報も出します。Cmd（Mac）か
            Ctrl を押しながら識別子をクリックすると、すぐに定義へジャンプします。
          </Text>
        )}
        <NavigationResult nav={nav} onOpen={onOpen} />
        <LineDetails key={detailLine} component={component} path={page.path} line={detailLine} />
      </Stack>
    </>
  );
}

/** ブラウザの localStorage。使えない設定のブラウザでは undefined。 */
function browserStorage(): WrapStorage | undefined {
  try {
    return typeof window === "undefined" ? undefined : window.localStorage;
  } catch {
    return undefined;
  }
}

/** 長い行を折り返すか。切り替えたら localStorage に覚え、次に読む画面を開いたときも同じにする。 */
function useWrapPreference(): [boolean, (wrap: boolean) => void] {
  const [wrap, setWrap] = useState(() => loadWrap(browserStorage()));
  const change = (next: boolean) => {
    setWrap(next);
    saveWrap(browserStorage(), next);
  };
  return [wrap, change];
}
