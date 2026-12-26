import { Anchor, Button, Code, Group, Stack, Text } from "@mantine/core";
import type { SourceLink } from "../../gen/ui/v1/ui_pb";
import { EmptyState } from "../../ui/EmptyState";
import { Loading } from "../../ui/Loading";
import type { Navigation, NavigationKind, SourceSelection } from "./useSourceNavigation";
import { FailureAlert } from "../../ui/FailureAlert";

const navigationButtons: readonly (readonly [NavigationKind, string])[] = [
  ["definition", "定義へ"],
  ["implementations", "実装の一覧"],
  ["callers", "呼び出し元"],
];

/** 選んだ識別子と、そこから定義、実装、呼び出し元を探すボタン。 */
export function SelectedIdentifier({
  selection,
  disabled,
  onFind,
}: {
  selection: SourceSelection;
  disabled: boolean;
  onFind: (kind: NavigationKind) => void;
}) {
  return (
    <Group role="group" aria-label="選んだ識別子" gap="xs">
      <Text size="sm">
        選んだ識別子: <Code>{selection.name}</Code>（{selection.line} 行目）
      </Text>
      <Group gap="xs">
        {navigationButtons.map(([kind, label]) => (
          <Button key={kind} variant="default" disabled={disabled} onClick={() => onFind(kind)}>
            {label}
          </Button>
        ))}
      </Group>
    </Group>
  );
}

/** 探した結果。見つかった位置の一覧を出し、選ぶと onOpen で開く。 */
export function NavigationResult({ nav, onOpen }: { nav: Navigation; onOpen: (link: SourceLink) => void }) {
  switch (nav.state) {
    case "idle":
      return null;
    case "loading":
      return <Loading>探しています。</Loading>;
    case "failed":
      return <FailureAlert failure={nav.failure} />;
    case "loaded":
      if (nav.links.length === 0) {
        return <EmptyState kind="no-match">{nav.title}は、参照先のリポジトリの中に見つかりませんでした。</EmptyState>;
      }
      return (
        <Stack component="ul" aria-label={nav.title} gap={2} m={0} p={0} style={{ listStyle: "none" }}>
          {nav.links.map((link, i) => {
            const where = `${link.position?.path ?? ""}:${(link.position?.line ?? 0n).toString()}`;
            return (
              <Group component="li" key={i} gap="xs" wrap="nowrap">
                <Button
                  variant="subtle"
                  ff="monospace"
                  onClick={() => onOpen(link)}
                  styles={{ label: { whiteSpace: "normal", overflowWrap: "anywhere", textAlign: "left" } }}
                  h="auto"
                >
                  {where}
                </Button>
                {link.permalink ? (
                  <>
                    {" "}
                    <Anchor
                      href={link.permalink}
                      target="_blank"
                      rel="noopener noreferrer"
                      aria-label={`${where} の permalink`}
                      size="xs"
                    >
                      permalink
                    </Anchor>
                  </>
                ) : null}
              </Group>
            );
          })}
        </Stack>
      );
  }
}
