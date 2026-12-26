import { Alert, Button, Group, Stack, Text } from "@mantine/core";
import { useState } from "react";
import { operationLabel } from "./useRunningOperation";

/** 確認の画面を開いているあいだに進んだクラスタの操作（useOperationGate）。 */
export interface OperationGate {
  /** 進行中の操作の名前。なければ空。 */
  running: string;
  /** 終わったあと、まだ利用者が内容を確かめていない操作の名前。なければ空。 */
  finished: string;
  /** 内容を確かめたことにして、先に進めるようにする。 */
  confirm: () => void;
}

/**
 * 確認の画面を開いているあいだに進んだ操作を覚える。operation は進行中の操作の名前（なければ空）。操作が終わっても、利用者が
 * 内容を確かめ直すまでは先に進めない。終わった瞬間に押せるようにすると、前に開いた確認から、意図しない起動や消去が始まる。
 */
export function useOperationGate(operation: string): OperationGate {
  const [seen, setSeen] = useState(operation);
  if (operation !== "" && operation !== seen) {
    setSeen(operation);
  }
  return { running: operation, finished: operation === "" ? seen : "", confirm: () => setSeen("") };
}

/** gate を通れるか（操作が進行中でなく、確かめ直しも要らないか）。 */
export function isOpen({ running, finished }: OperationGate): boolean {
  return running === "" && finished === "";
}

/** 先に進めない理由と、確かめ直すボタン。action は、できないこと（例: クラスタを起動できません）。進めるなら何も出さない。 */
export function OperationNotice({ gate, action }: { gate: OperationGate; action: string }) {
  if (gate.running !== "") {
    return (
      <Alert color="neutral" title="別の操作が進行中です">
        {operationLabel(gate.running)}が進行中です。終わるまで、{action}。選んだ内容は、このまま残ります。
      </Alert>
    );
  }
  if (gate.finished === "") {
    return null;
  }
  return (
    <Alert color="warning" title="この確認を開いているあいだに、別の操作がありました">
      <Stack gap="xs">
        <Text size="sm">
          {operationLabel(gate.finished)}
          が終わりました。この確認の内容は、そのあとの状態に合わせてあります。もう一度確かめて「内容を確かめた」を押すまで、
          {action}。
        </Text>
        <Group>
          <Button size="xs" variant="default" onClick={gate.confirm}>
            内容を確かめた
          </Button>
        </Group>
      </Stack>
    </Alert>
  );
}
