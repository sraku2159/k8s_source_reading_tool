import { Divider } from "@mantine/core";
import type { CSSProperties, ReactNode } from "react";
import { Group as PanelGroup, Panel, Separator } from "react-resizable-panels";
import { goalBarHeight, headerHeight } from "./chrome";

/** 本文と横のパネルを並べる高さ。ヘッダーとゴールの一覧と、本文の上下の余白を除いた残り。 */
const layoutHeight = `calc(100dvh - ${headerHeight + goalBarHeight}px - 2 * var(--mantine-spacing-md) - var(--mantine-spacing-sm))`;

/** 横のパネルの幅（グループの幅に対する割合）。本文を広く取る。 */
const sideSize = { defaultSize: "35%", minSize: "20%", maxSize: "60%" } as const;

/** 本文のいちばん狭い幅。 */
const mainMinSize = "30%";

const scrollStyle: CSSProperties = { overflow: "auto" };

const separatorStyle: CSSProperties = {
  display: "flex",
  justifyContent: "center",
  width: "var(--mantine-spacing-sm)",
};

/**
 * 本文（main）と横のパネル（side）を左右に並べる。横のパネルは開いたままで、あいだの仕切りで幅を変えられる。
 * 本文と横のパネルは、それぞれの中でスクロールする。id はパネルの id の頭に付ける。
 */
export function SidePanelLayout({ id, main, side }: { id: string; main: ReactNode; side: ReactNode }) {
  return (
    <PanelGroup orientation="horizontal" style={{ height: layoutHeight }}>
      <Panel id={`${id}-main`} minSize={mainMinSize} style={scrollStyle}>
        {main}
      </Panel>
      <Separator aria-label="横のパネルの幅を変える" style={separatorStyle}>
        <Divider orientation="vertical" />
      </Separator>
      <Panel id={`${id}-side`} {...sideSize} style={scrollStyle}>
        {side}
      </Panel>
    </PanelGroup>
  );
}
