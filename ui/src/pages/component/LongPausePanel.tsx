import { Alert, Button, Code, List, Stack, Text } from "@mantine/core";
import type { FlagSetting } from "../../gen/ui/v1/ui_pb";

/** 長く止めるときの値の1行。名前、デフォルト値、入れる値。 */
export interface LongPauseRow {
  readonly name: string;
  readonly defaultValue: string;
  readonly value: string;
}

/**
 * 長く止めるときの値（GetComponentSettingsResponse.longPauseFlags）を、--help の並びの順に、デフォルト値と合わせて
 * 返す。flags にない名前は出さない（入力に入れられないため）。
 */
export function longPauseRows(
  longPause: Readonly<Record<string, string>>,
  flags: readonly FlagSetting[],
): LongPauseRow[] {
  return flags
    .filter((f) => Object.hasOwn(longPause, f.name))
    .map((f) => ({ name: f.name, defaultValue: f.default, value: longPause[f.name] }));
}

/** なぜ要るか。 */
const whyText =
  "このコンポーネントは leader election に加わり、決まった間隔でリースを更新します。更新を始めてから更新の期限（Kubernetes のデフォルトで10秒）までに終わらないと、このコンポーネントはリーダーを失って終わります。これが起きうるのは、リースの更新の途中でこのコンポーネントを止めたときと、kube-apiserver か etcd を止めて更新が届かないときです。次の更新を待っているあいだに止めたときは、期限より長く止めても動き続けます。リーダーを失ったときは、kaidoku-dev がコンポーネントを起動し直し、トレースに「起動し直し」の行を残します。";

/** ボタンが何をするか。 */
const whatText =
  "下のボタンを押すと、リースの期間と更新の期限を延ばす次の値が表の入力に入ります。更新の期限（--leader-elect-renew-deadline）までは、リーダーを失わずに止めていられます。ビルドし直すと値が反映され、kaidoku-dev は起動する前に、前のプロセスが残した leader election のロック（Lease、Kubernetes v1.19 以前は Endpoints も）を消します。値を空にすると、デフォルト値に戻ります。";

/**
 * Delve のブレークポイントで長く止めたいときに、リースの期間を延ばす値を入力に入れるボタン（#124、
 * docs/experiments/0005-breakpoint-lease.md の案B）。何をするかを隠さないように、入れるフラグと値、なぜ要るかを
 * ボタンの前に出す。押しても入力に入れるだけで、ビルドし直すまでは反映しない。
 */
export function LongPausePanel({ rows, onApply }: { rows: readonly LongPauseRow[]; onApply: () => void }) {
  if (rows.length === 0) {
    return null;
  }
  return (
    <Alert variant="light" title="ブレークポイントで長く止めるとき">
      <Stack gap="xs">
        <Text size="sm">{whyText}</Text>
        <Text size="sm">{whatText}</Text>
        <List size="sm" spacing={2}>
          {rows.map((r) => (
            <List.Item key={r.name}>
              <Code>--{r.name}</Code>: デフォルト値 <Code>{r.defaultValue || "（空）"}</Code> → <Code>{r.value}</Code>
            </List.Item>
          ))}
        </List>
        <div>
          <Button size="xs" variant="light" onClick={onApply}>
            リースの期間を延ばす値を入れる
          </Button>
        </div>
      </Stack>
    </Alert>
  );
}
