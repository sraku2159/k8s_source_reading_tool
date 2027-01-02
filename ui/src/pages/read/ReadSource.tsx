import { Box, Button, Group, Stack, Switch, Text, TextInput } from "@mantine/core";
import { useMemo, useState, type CSSProperties, type ReactNode } from "react";
import type { OpenSourceResponse, SourceLink } from "../../gen/ui/v1/ui_pb";
import { usePaneExpansion } from "../../ui/expandedPane";
import { Glyph } from "../../ui/Glyph";
import { actionIcons } from "../../ui/icons";
import { UnrecordedAlert } from "../../cluster/UnrecordedAlert";
import { Loading } from "../../ui/Loading";
import { RunningOperationNote } from "../../cluster/RunningOperationNote";
import { LeftOutOfRecordingNote } from "../component/LeftOutOfRecordingNote";
import { RecordRebuild } from "../component/RecordRebuild";
import { LineBreakpointNotes, ShiftedBreakpointsNote } from "../breakpoint/LineBreakpointNotes";
import { useLineBreakpoints } from "../breakpoint/useLineBreakpoints";
import type { RebuildCause } from "../component/settings";
import { LineDetails } from "../source/LineDetails";
import { outsideRepositoryNote } from "../source/source";
import { SourceHeading } from "../source/SourceHeading";
import { SourceSizeControls } from "../source/SourceSizeControls";
import { NavigationResult, SelectedIdentifier } from "../source/SourceNavigation";
import { useSourcePage } from "../source/useSourcePage";
import { whyNoNavigation, whyNotEditable } from "../source/sourceTrace";
import { sourceTokensNote, useSourceTokens } from "../source/useSourceTokens";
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
import { lineChanges, lineChangesSummary } from "./lineChanges";
import { currentContent, discardUnsaved, hasUnsaved, savedAs, startEdit, withDraft } from "./sourceEdit";
import { RebuildFailure } from "./RebuildFailure";
import { SourceView } from "./SourceView";
import { useSaveAndRebuild } from "./useSaveAndRebuild";
import { FailureAlert, FailureText } from "../../ui/FailureAlert";
import type { FailureNotice } from "../../api/failure";

/** 読む画面の真ん中のソースが受け取るもの。 */
export interface ReadSourceProps {
  /** デフォルトは center。 */
  place?: "center" | "stop";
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
 * 読む画面の真ん中のソース。component をトレースに記録したときのビルドの参照先の、stack の最後の位置のファイルをエディタで色付きで
 * 出し、その行に色を付けて真ん中に出す。識別子から定義、実装、呼び出し元を探し、選んだ位置は onOpen に渡す。
 * 並びに2つ以上あれば「前の位置に戻る」を出す。真ん中のパネルの残りの高さいっぱいに広がる（親は高さの決まった縦の
 * flex にする）。
 */
export function ReadSource({ place = "center", component, stack, onBack, wrap, onWrap, onOpen }: ReadSourceProps) {
  const current = currentLocation(stack);
  return (
    <Stack gap="xs" style={fillStyle}>
      {canGoBack(stack) ? (
        <Group>
          <Button leftSection={<Glyph icon={actionIcons.back} />} variant="default" onClick={onBack}>
            前の位置に戻る
          </Button>
        </Group>
      ) : null}
      <SourceAt
        key={`${stack.length}\n${current.file}\n${current.line}`}
        place={place}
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

/**
 * ソースを出す場所。center は真ん中、stop は真ん中に出した止まったところのソース（StopSource。読むだけで、定義は同じ場所に
 * 開く）、side は横のパネルの「定義」タブ。
 */
export type SourcePlace = "center" | "stop" | "side";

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
 * 1つの位置のソース。位置ごとに key で作り直す。真ん中（center と stop）では行の周辺情報も出す。横のパネル（side）は幅が
 * 狭いので、見出しとエディタと識別子から探す部分だけを出す。
 */
export function SourceAt({ component, location, ...rest }: SourceAtProps) {
  const page = useSourcePage(component, location.file, location.line);
  switch (page.state) {
    case "loading":
      return withSizeControls(<Loading>ソースコードを読んでいます。</Loading>);
    case "failed":
      return withSizeControls(<FailureAlert failure={page.failure} />);
    case "outside":
      return withSizeControls(<Text size="sm">{outsideRepositoryNote}</Text>);
    case "loaded":
      return <SourceBody component={component} page={page.page} {...rest} />;
  }
}

/** ソースコードを出せないあいだも、広げたペインを元の大きさに戻せるよう、大きさを変える操作を上に出す。 */
function withSizeControls(content: ReactNode) {
  return (
    <>
      <Group justify="flex-end">
        <SourceSizeControls />
      </Group>
      {content}
    </>
  );
}

interface SourceBodyProps extends Omit<SourceAtProps, "location"> {
  page: OpenSourceResponse;
}

function SourceBody({ place, component, page, wrap, onWrap, onOpen }: SourceBodyProps) {
  const target = Number(page.line);
  const [selection, setSelection] = useState<SourceSelection>();
  const blocked = whyNoNavigation(page);
  const { nav, find, reset } = useSourceNavigation(component, page.path, onOpen, blocked);
  // 書き換えは真ん中だけでできる。取り消すときは、エディタを作り直して最後に残した中身に戻す。
  const canEdit = place === "center";
  const notEditable = canEdit ? whyNotEditable(component, page) : undefined;
  const [editing, setEditing] = useState(false);
  const [session, setSession] = useState(() => startEdit(page.edit, page.content));
  const [discards, setDiscards] = useState(0);
  const [note, setNote] = useState("");
  const save = useSaveAndRebuild(component, page.path);
  const unsaved = hasUnsaved(session);
  // 開いたあとに書き換えたか。バージョンに残しても、ビルドに失敗すれば最後のビルドには入っていない。
  const edited = unsaved || session.base !== page.edit;
  // コミットのソース（バージョンを重ねたファイルなら original_content、バージョンで足したファイルなら空）から、今の中身への違い。
  const committed = page.edited ? page.originalContent : page.content;
  const now = currentContent(session);
  const changes = useMemo(() => lineChanges(committed, now), [committed, now]);
  const summary = lineChangesSummary(changes);
  const breakpoints = useLineBreakpoints(component, page, now);
  const tokens = useSourceTokens(component, page.path, page.edit, blocked);
  const tokensNote = sourceTokensNote(tokens);
  // gopls は開いたときの中身で語を返すので、書き換えた中身や、バージョンに残したあとの中身には渡さない。
  const shownTokens = tokens.state === "loaded" && session.shown === page.content ? tokens.spans : undefined;
  const discard = () => {
    setSession(discardUnsaved);
    setDiscards((n) => n + 1);
  };
  const saveAndRebuild = () => {
    const content = currentContent(session);
    save.saveAndRebuild({ base: session.base, content, note }, (id) => {
      setSession((s) => savedAs(s, id, content));
      setNote("");
    });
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

  const expanded = usePaneExpansion()?.expanded ?? false;

  // 周辺情報を出す行。識別子を選んだらその行、まだなら開いた行。
  const detailLine = selection?.line ?? target;
  return (
    <>
      <SourceHeading component={component} page={page} />
      <Group justify="flex-end">
        {canEdit ? (
          <Switch
            label="ソースを書き換える"
            checked={editing}
            disabled={notEditable !== undefined}
            onChange={(event) => setEditing(event.currentTarget.checked)}
          />
        ) : null}
        {onWrap ? (
          <Switch label="長い行を折り返す" checked={wrap} onChange={(event) => onWrap(event.currentTarget.checked)} />
        ) : null}
        <SourceSizeControls />
      </Group>
      {notEditable ? (
        <Text size="xs" c="dimmed">
          {notEditable}
        </Text>
      ) : null}
      {summary ? (
        <Text size="sm" c="dimmed">
          {summary}
        </Text>
      ) : null}
      {tokensNote ? (
        <Text component="div" size="xs" c="dimmed">
          <FailureText failure={tokensNote} />
        </Text>
      ) : null}
      {edited ? <ShiftedBreakpointsNote lines={breakpoints.shifted} /> : null}
      {unsaved ? (
        <Stack role="group" aria-label="書き換え" gap="xs">
          <Text size="sm">{changedNote}</Text>
          <Group gap="xs" align="flex-end">
            <TextInput
              label="バージョンに付けるメモ（なくてもよい）"
              size="xs"
              value={note}
              onChange={(event) => setNote(event.currentTarget.value)}
              style={{ flex: "1 1 12rem" }}
            />
            <Button
              leftSection={<Glyph icon={actionIcons.rebuild} size="small" />}
              size="xs"
              onClick={saveAndRebuild}
              loading={save.saving}
              disabled={save.busy}
            >
              バージョンを残してビルドし直す
            </Button>
            <Button
              leftSection={<Glyph icon={actionIcons.undo} size="small" />}
              variant="default"
              size="xs"
              onClick={discard}
              disabled={save.saving}
            >
              書き換えを取り消す
            </Button>
          </Group>
          <RunningOperationNote operation={save.operation} blocked="ビルドし直せません" />
          <LeftOutOfRecordingNote />
          <RecordRebuild choice={save.recording} disabled={save.busy} />
        </Stack>
      ) : null}
      <EditProgress
        saveError={save.saveError}
        sending={save.rebuild.sending}
        notice={save.rebuild.notice}
        error={save.rebuild.error}
        cause={save.rebuild.cause}
        component={component}
      />
      <UnrecordedAlert unrecorded={save.recording.unrecorded} />
      <LineBreakpointNotes breakpoints={breakpoints} keys="editor" />
      <Box style={editorStyle}>
        <SourceView
          key={discards}
          path={page.path}
          content={session.shown}
          line={target}
          wrap={wrap}
          editable={canEdit && editing}
          changes={changes}
          tokenSpans={shownTokens}
          onChange={(draft) => setSession((s) => withDraft(s, draft))}
          onSelect={select}
          onDefinition={jumpToDefinition}
          breakpoints={breakpoints.marks}
          onToggleBreakpoint={breakpoints.toggle}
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
            {expanded && place === "center" ? expandedCenterHint : identifierHints[place]}
          </Text>
        )}
        <NavigationResult nav={nav} onOpen={onOpen} />
        {place !== "side" ? (
          <LineDetails
            key={detailLine}
            component={component}
            path={page.path}
            line={detailLine}
            traceSource={page.traceSource}
            breakpoints={breakpoints}
          />
        ) : null}
      </Stack>
    </>
  );
}

/** 書き換えたときの説明。 */
const changedNote =
  "書き換えた中身はまだバージョンに残していません。ほかの位置に移ると消えます。定義や呼び出し元はビルドしたソースで探します。";

interface EditProgressProps {
  saveError?: FailureNotice;
  sending: boolean;
  notice?: string;
  error?: FailureNotice;
  cause?: RebuildCause;
  /** ビルドし直したコンポーネント。 */
  component: string;
}

/** バージョンを残してビルドし直したときの進み具合。失敗はその理由、進めている途中と終わったときは通知を出す。 */
function EditProgress({ saveError, sending, notice, error, cause, component }: EditProgressProps) {
  if (saveError) {
    return <FailureAlert failure={saveError} />;
  }
  if (error) {
    return <RebuildFailure component={component} failure={error} cause={cause} />;
  }
  if (sending) {
    return <Text size="sm">ビルドし直しを頼んでいます。</Text>;
  }
  return notice ? (
    <Text size="sm" role="status">
      {notice}
    </Text>
  ) : null;
}

/** まだ識別子を選んでいないときの説明。 */
const identifierHints: Record<SourcePlace, string> = {
  center:
    "識別子にカーソルを置くと、定義、実装、呼び出し元を探せます。その行の周辺情報も出します。Cmd（Mac）か Ctrl を押しながら識別子をクリックすると、横のパネルの「定義」タブに定義を開きます。",
  stop: "識別子にカーソルを置くと、定義、実装、呼び出し元を探せます。その行の周辺情報も出します。Cmd（Mac）か Ctrl を押しながら識別子をクリックすると、ここに定義を開きます。",
  side: "識別子にカーソルを置くと、定義、実装、呼び出し元を探せます。Cmd（Mac）か Ctrl を押しながら識別子をクリックすると、このタブに次の定義を開きます。",
};

/** 真ん中のソースを画面いっぱいに広げているときの説明。「定義」タブは隠れているので、元の大きさに戻してから開く。 */
const expandedCenterHint =
  "識別子にカーソルを置くと、定義、実装、呼び出し元を探せます。その行の周辺情報も出します。Cmd（Mac）か Ctrl を押しながら識別子をクリックすると、元の大きさに戻して、横のパネルの「定義」タブに定義を開きます。";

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
