import { Alert, Button, Code, Group, List, Stack, Text } from "@mantine/core";
import type { CSSProperties } from "react";
import type { FlagSetting } from "../../gen/ui/v1/ui_pb";

/** 長く止めるときの値の1行。名前、デフォルト値、動かしたい値、入力に入れる文字列（空ならデフォルト値に戻す）。 */
export interface LongPauseRow {
  readonly name: string;
  readonly defaultValue: string;
  readonly value: string;
  readonly input: string;
}

/**
 * 長く止めるときの値（GetComponentSettingsResponse.longPauseFlags）を、--help の並びの順に、デフォルト値と合わせて
 * 返す。flags にない名前は出さない（入力に入れられないため）。デフォルト値と同じ値（リースを取り直す間隔の 2s）は、別の値を
 * 指定しているときだけ、デフォルト値に戻す行にする。デフォルト値のまま動いているのに入れると、変えていない起動オプションを渡し
 * 続けることになるため。
 */
export function longPauseRows(
  longPause: Readonly<Record<string, string>>,
  flags: readonly FlagSetting[],
): LongPauseRow[] {
  return flags
    .filter((f) => Object.hasOwn(longPause, f.name))
    .filter((f) => longPause[f.name] !== f.default || (f.value !== undefined && f.value !== f.default))
    .map((f) => {
      const value = longPause[f.name];
      return { name: f.name, defaultValue: f.default, value, input: value === f.default ? "" : value };
    });
}

/** なぜ要るか。 */
const whyText =
  "更新を始めてから更新の期限（Kubernetes のデフォルトで10秒）までに終わらないと、リーダーを失います。これが起きうるのは、リースの更新の途中でこのコンポーネントを止めたときと、kube-apiserver か etcd を止めて更新が届かないときです。次の更新を待っているあいだに止めたときは、期限より長く止めても動き続けます。リーダーを失ったときは、kaidoku-dev が「ツールの設定」で決めた回数までコンポーネントを起動し直し、トレースに「起動し直し」の行を残します。";

/** 値を入れると何が変わるか。 */
const whatText =
  "更新の期限（--leader-elect-renew-deadline）までは、リーダーを失わずに止めていられます。ビルドし直すと値が反映され、kaidoku-dev は起動する前に、前のプロセスが残した leader election のロック（Lease、Kubernetes v1.19 以前は Endpoints も）を消します。値を空にすると、デフォルト値に戻ります。";

/**
 * Delve のブレークポイントで長く止めたいときに、リースの期間を延ばす値を入力に入れるボタン（#124、
 * docs/experiments/0005-breakpoint-lease.md の案B）。何をするかを隠さないように、入れるフラグと値、なぜ要るかを
 * ボタンの前に出す。設定値の一覧が画面の外に押し出されないように、細かい説明は「くわしく」に畳む。押しても入力に入れるだけで、
 * ビルドし直すまでは反映しない。
 */
export function LongPausePanel({ rows, onApply }: { rows: readonly LongPauseRow[]; onApply: () => void }) {
  if (rows.length === 0) {
    return null;
  }
  return (
    <Alert variant="light" title="ブレークポイントで長く止めるとき">
      <Stack gap={6}>
        <Group gap="xs" justify="space-between">
          <Text size="sm" style={{ flex: "1 1 20em" }}>
            リースの更新の途中で10秒より長く止めると、リーダーを失って終わります。次の値なら、長く止められます。
          </Text>
          <Button size="xs" variant="light" onClick={onApply} style={{ flex: "none" }}>
            リースの期間を延ばす値を入れる
          </Button>
        </Group>
        <List size="sm" listStyleType="none" style={rowsStyle}>
          {rows.map((r) => (
            <List.Item key={r.name}>
              <Code>--{r.name}</Code>: デフォルト値 <Code>{r.defaultValue || "（空）"}</Code> → <Code>{r.value}</Code>
            </List.Item>
          ))}
        </List>
        <details>
          <Text component="summary" size="sm" style={{ cursor: "pointer" }}>
            くわしく（いつリーダーを失うか、値を入れると何が変わるか）
          </Text>
          <Stack gap="xs" mt="xs">
            <Text size="sm">{whyText}</Text>
            <Text size="sm">{whatText}</Text>
          </Stack>
        </details>
      </Stack>
    </Alert>
  );
}

/** 値の並び。設定値の一覧を下に押し出さないように、幅があれば1行に並べる。 */
const rowsStyle: CSSProperties = { display: "flex", flexWrap: "wrap", columnGap: "var(--mantine-spacing-lg)" };
