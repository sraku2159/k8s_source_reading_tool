import { Alert, Button, Group, Text } from "@mantine/core";
import type { FailureNotice } from "../../api/failure";
import { isOpen, OperationNotice, useOperationGate } from "../../cluster/OperationGate";
import { ActionError } from "../../ui/ActionError";
import { AppModal } from "../../ui/AppModal";
import { keptRecords, removedObjects } from "./resetData";

/**
 * 「データを初期化」の確認。何が消えて何が残るかと、元に戻せないことを出し、選んだときだけ消す。動いているコンポーネントがあると
 * バックエンドが断る（usecase.Cluster.ResetData）ので、消すボタンを使えなくして、先にすることを書く。
 * running は動いているコンポーネント、stuck はそのうち止め終えられないもの、unreadable は状態を読めず、動いているか分からないもの。operation は進行中のクラスタの操作の名前（なければ空）。resetting は消し始めるよう頼んでいる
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
  stuck: readonly string[];
  unreadable: readonly string[];
  operation: string;
  resetting: boolean;
  failure: FailureNotice | undefined;
  onReset: () => void;
  onClose: () => void;
}

function Confirm({ running, stuck, unreadable, operation, resetting, failure, onReset, onClose }: ConfirmProps) {
  const gate = useOperationGate(operation);
  return (
    <>
      <Text size="sm">
        etcd のデータを消します。{removedObjects}が消え、次に起動すると、空の状態から始まります。元には戻せません。
      </Text>
      <Text size="sm">
        {keptRecords}
        は消えません。ビルドしたバイナリと、変えた起動オプションも残ります。
      </Text>
      <OperationNotice gate={gate} action="データを消せません" />
      {operation !== "" ? null : stuck.length > 0 ? (
        <Alert color="warning" title="停止が完了しないコンポーネントがあるので、まだ消せません">
          {stuck.join("、")}{" "}
          のプロセスが残っています。アタッチしているプロセス（デバッガなど）を終わらせると止まります。理由は、全体図の「停止が完了しないコンポーネントがあります」に出ます。
        </Alert>
      ) : running.length > 0 ? (
        <Alert color="neutral" title="クラスタが動いているので、まだ消せません">
          {running.join("、")}{" "}
          が動いています。先に「クラスタを停止」を押してください。すぐに起動し直すなら、「クラスタを起動」の確認で「消して起動」を選ぶと、止めてから消して、起動します。
        </Alert>
      ) : unreadable.length > 0 ? (
        <Alert color="warning" title="状態を読めないコンポーネントがあるので、まだ消せません">
          {unreadable.join("、")}{" "}
          が動いているか分かりません。理由は、全体図の「状態を読めないコンポーネントがあります」に出ます。
        </Alert>
      ) : null}
      <ActionError failure={failure} />
      <Group gap="xs" justify="flex-end">
        {/* 元に戻せないので、開いてすぐ Enter を押しても消えないように、はじめは消さないほうを選んでおく。 */}
        <Button data-autofocus variant="default" disabled={resetting} onClick={onClose}>
          消さない
        </Button>
        <Button
          color="danger"
          disabled={!isOpen(gate) || running.length > 0 || unreadable.length > 0}
          loading={resetting}
          onClick={onReset}
        >
          データを消す
        </Button>
      </Group>
    </>
  );
}
