import { Button, Group, Stack, Text } from "@mantine/core";
import type { CSSProperties } from "react";
import { PaneExpansionProvider, useExpandablePane } from "../../ui/expandedPane";
import { Glyph } from "../../ui/Glyph";
import { actionIcons } from "../../ui/icons";
import { canGoBackDefinition, canGoForwardDefinition, definitionAt, type DefinitionLocation } from "./definitionView";
import { SourceAt } from "./ReadSource";
import type { DefinitionHistoryControls } from "./useDefinitionHistory";

interface DefinitionPanelProps {
  definitions: DefinitionHistoryControls;
  wrap: boolean;
  /** 「真ん中で開く」を押したとき。今のステップにソースがないときと、別のコンポーネントのソースのときは undefined（ボタンを押せなくする）。 */
  onOpenInCenter: ((location: DefinitionLocation) => void) | undefined;
}

/** 縦の flex の中で、残りの高さいっぱいに広がる。中身が縮められるよう、いちばん小さい高さを 0 にする。 */
const fillStyle: CSSProperties = { flex: "1 1 auto", minHeight: 0, display: "flex", flexDirection: "column" };

/**
 * 横のパネルの「定義」タブ。真ん中のソースで開いた定義を、真ん中のソースを残したまま出す。タブの中で開いた定義を
 * 前へと次へでたどれ、「真ん中で開く」で真ん中のソースに移せる。タブの中で Cmd か Ctrl を押しながら識別子を
 * クリックすると、次の定義をこのタブに開く。
 */
export function DefinitionPanel({ definitions, wrap, onOpenInCenter }: DefinitionPanelProps) {
  const { current, history, open, back, forward } = definitions;
  const pane = useExpandablePane();
  if (!current) {
    return (
      <Text size="sm" c="dimmed">
        真ん中のソースで Cmd（Mac）か Ctrl
        を押しながら識別子をクリックするか、「定義へ」を押すと、その定義をここに開きます。
      </Text>
    );
  }
  return (
    <Stack component="section" aria-label="定義のソース" gap="xs" style={fillStyle} {...pane.props}>
      <Group gap="xs">
        <Button
          leftSection={<Glyph icon={actionIcons.historyBack} />}
          variant="default"
          aria-label="定義の前へ"
          disabled={!canGoBackDefinition(history)}
          onClick={back}
        >
          前へ
        </Button>
        <Button
          rightSection={<Glyph icon={actionIcons.historyForward} />}
          variant="default"
          aria-label="定義の次へ"
          disabled={!canGoForwardDefinition(history)}
          onClick={forward}
        >
          次へ
        </Button>
        <Button
          leftSection={<Glyph icon={actionIcons.openInCenter} />}
          variant="default"
          disabled={!onOpenInCenter}
          onClick={() => {
            pane.expansion.collapse();
            onOpenInCenter?.(current);
          }}
        >
          真ん中で開く
        </Button>
      </Group>
      {onOpenInCenter ? null : (
        <Text size="xs" c="dimmed">
          このソースは今のステップと別のコンポーネントのものか、今のステップにソースがないので、真ん中では開けません。
        </Text>
      )}
      <PaneExpansionProvider value={pane.expansion}>
        <SourceAt
          key={`${history.index}\n${current.component}\n${current.path}\n${current.line}`}
          place="side"
          component={current.component}
          location={{ file: current.path, line: current.line }}
          wrap={wrap}
          onOpen={(link) => {
            const next = definitionAt(current.component, link);
            if (next) {
              open(next);
            }
          }}
        />
      </PaneExpansionProvider>
    </Stack>
  );
}
