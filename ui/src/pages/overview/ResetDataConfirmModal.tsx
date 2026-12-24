import { Alert, Button, Group, Text } from "@mantine/core";
import { operationLabel } from "../../cluster/useRunningOperation";
import { AppModal } from "../../ui/AppModal";
import { keptRecords, removedObjects } from "./resetData";

/**
 * 「データを初期化」の確認。何が消えて何が残るかと、元に戻せないことを出し、選んだときだけ消す。動いているコンポーネントがあると
 * バックエンドが断る（usecase.Cluster.ResetData）ので、消すボタンを使えなくして、先にすることを書く。
 * running は動いているコンポーネント。operation は進行中のクラスタの操作の名前（なければ空）。resetting は消し始めるよう頼んでいる
 * 途中か、failure は始められなかった理由。
 */
export function ResetDataConfirmModal({ opened, ...body }: { opened: boolean } & ConfirmProps) {
  return (
    <AppModal opened={opened} title="データを初期化する前の確認" onClose={body.onClose}>
      <Confirm {...body} />
    </AppModal>
  );
}

interface ConfirmProps {
  running: readonly string[];
  operation: string;
  resetting: boolean;
  failure: string | undefined;
  onReset: () => void;
  onClose: () => void;
}

function Confirm({ running, operation, resetting, failure, onReset, onClose }: ConfirmProps) {
  return (
    <>
      <Text size="sm">
        etcd のデータを消します。{removedObjects}が消え、次に起動すると、空の状態から始まります。元には戻せません。
      </Text>
      <Text size="sm">
        {keptRecords}
        は消えません。ビルドしたバイナリと、変えた起動オプションも残ります。
      </Text>
      {operation !== "" ? (
        <Alert color="neutral" title="別の操作が進行中です">
          {operationLabel(operation)}が進行中です。終わるまで、データを消せません。
        </Alert>
      ) : running.length > 0 ? (
        <Alert color="neutral" title="クラスタが動いているので、まだ消せません">
          {running.join("、")}{" "}
          が動いています。先に「クラスタを停止」を押してください。すぐに起動し直すなら、「クラスタを起動」の確認で「消して起動」を選ぶと、止めてから消して、起動します。
        </Alert>
      ) : null}
      {failure ? <Alert color="danger">{failure}</Alert> : null}
      <Group gap="xs" justify="flex-end">
        {/* 元に戻せないので、開いてすぐ Enter を押しても消えないように、はじめは消さないほうを選んでおく。 */}
        <Button data-autofocus variant="default" disabled={resetting} onClick={onClose}>
          消さない
        </Button>
        <Button color="danger" disabled={operation !== "" || running.length > 0} loading={resetting} onClick={onReset}>
          データを消す
        </Button>
      </Group>
    </>
  );
}
