import { Button, Divider, Group } from "@mantine/core";
import { useRef, useState, type CSSProperties, type ReactNode } from "react";
import { Group as PanelGroup, Panel, Separator, usePanelRef } from "react-resizable-panels";
import { goalBarHeight, headerHeight } from "./chrome";
import { Glyph } from "./Glyph";
import { actionIcons } from "./icons";
import { createPreference, type Preference } from "./preference";
import { isWide, minSidePanelSize, parseSidePanelSize, sidePanelSizes } from "./sidePanel";
import { useNarrowScreen } from "./useNarrowScreen";

/** 本文と横のパネルを並べる高さ。ヘッダーとゴールの一覧と、本文の上下の余白を除いた残り。 */
const layoutHeight = `calc(100dvh - ${headerHeight + goalBarHeight}px - 2 * var(--mantine-spacing-md) - var(--mantine-spacing-sm))`;

/** 横のパネルの大きさの範囲（グループの幅に対する割合。狭い画面では高さに対する割合）。本文を広く取る。 */
const sideSize = { minSize: `${minSidePanelSize}%`, maxSize: `${sidePanelSizes.wide}%` } as const;

/**
 * ブラウザに残す、横のパネルの大きさ。画面ごとに残し、さらに左右に並べたときと上下に並べたときで分ける（左右では幅の、
 * 上下では高さの割合になるため）。
 */
function savedSize(id: string, orientation: "horizontal" | "vertical"): Preference<number> {
  const key = `kaidoku-dev-side-panel:${id}:${orientation}`;
  const saved = savedSizes.get(key) ?? createPreference<number>(key, { parse: parseSidePanelSize, format: String });
  savedSizes.set(key, saved);
  return saved;
}

/** savedSize が作ったもの。ブラウザに残せないときも、画面を移って戻ったときに同じ大きさにするため、作り直さずに使う。 */
const savedSizes = new Map<string, Preference<number>>();

/** 本文のいちばん狭い幅。 */
const mainMinSize = "30%";

/**
 * 本文のスクロールする部分。Panel 自身をスクロールさせると、上下に並べたとき、ライブラリが付ける touch-action のために指で
 * 縦に動かせないので、Panel の中に置く。
 */
const mainStyle: CSSProperties = { height: "100%", overflow: "auto" };

/** 横のパネル。広げるボタンの行を上に残し、中身だけがスクロールする。 */
const sideStyle: CSSProperties = { display: "flex", flexDirection: "column", height: "100%" };
const sideBodyStyle: CSSProperties = { flex: "1 1 auto", minHeight: 0, overflow: "auto" };

const separatorStyle = {
  horizontal: { display: "flex", justifyContent: "center", width: "var(--mantine-spacing-sm)" },
  vertical: { display: "flex", flexDirection: "column", justifyContent: "center", height: "var(--mantine-spacing-sm)" },
} as const satisfies Record<string, CSSProperties>;

/**
 * 本文（main）と横のパネル（side）を左右に並べる。横のパネルは開いたままで、あいだの仕切りか「パネルを広げる」ボタンで
 * 大きさを変えられる。大きさを変えても中身は作り直さないので、開いたものとスクロールの位置は残る。狭い画面では、左右だと
 * どちらも読めない幅になるので、上下に並べる。本文と横のパネルは、それぞれの中でスクロールする。変えた大きさはブラウザに
 * 残し、次に開いたときも使う。id は画面ごとに変え、パネルの id の頭と、大きさを残すキーに使う。
 */
export function SidePanelLayout({ id, main, side }: { id: string; main: ReactNode; side: ReactNode }) {
  const orientation = useNarrowScreen() ? "vertical" : "horizontal";
  const panel = usePanelRef();
  const saved = savedSize(id, orientation);
  // 大きさを指定するのは開いたときだけ。そのあとはライブラリが持つ。
  const [initial] = useState(saved.get);
  const [wide, setWide] = useState(() => isWide(initial));
  // 広げる前の大きさ。「元の大きさに戻す」で使う。
  const before = useRef<number>(sidePanelSizes.normal);
  const toggle = () => {
    if (!wide) {
      before.current = panel.current?.getSize().asPercentage ?? sidePanelSizes.normal;
    }
    const next = wide ? before.current : sidePanelSizes.wide;
    panel.current?.resize(`${next}%`);
    saved.set(next);
  };
  return (
    <PanelGroup
      orientation={orientation}
      style={{ height: layoutHeight }}
      onLayoutChanged={(layout, { isUserInteraction }) => {
        const size = layout[`${id}-side`];
        if (isUserInteraction && size !== undefined) {
          saved.set(size);
        }
      }}
    >
      <Panel id={`${id}-main`} minSize={mainMinSize}>
        <div style={mainStyle}>{main}</div>
      </Panel>
      <Separator aria-label="横のパネルの幅を変える" style={separatorStyle[orientation]}>
        <Divider orientation={orientation === "horizontal" ? "vertical" : "horizontal"} />
      </Separator>
      <Panel
        id={`${id}-side`}
        {...sideSize}
        defaultSize={`${initial}%`}
        panelRef={panel}
        onResize={(size) => setWide(isWide(size.asPercentage))}
      >
        <div style={sideStyle}>
          <Group justify="flex-end" pb={4}>
            <Button
              size="compact-xs"
              variant="subtle"
              color="neutral"
              leftSection={<Glyph icon={wide ? actionIcons.unwiden : actionIcons.widen} size="small" />}
              onClick={toggle}
            >
              {wide ? "パネルを元の大きさに戻す" : "パネルを広げる"}
            </Button>
          </Group>
          <div style={sideBodyStyle}>{side}</div>
        </div>
      </Panel>
    </PanelGroup>
  );
}
