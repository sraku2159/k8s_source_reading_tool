import { Alert, List, Stack, Text } from "@mantine/core";
import { ErrorDetail } from "../../ui/ErrorDetail";
import { UnplacedItemList } from "../trace/UnplacedItemList";
import type { ChangeNote } from "./changeNote";

/** 変更は受け付けたが、記録の途中のトレースに反映できなかったものと、その理由、いつから効くか。lead は、何を変えたかの文。 */
export function ChangeNoteAlert({ note, label, lead }: { note: ChangeNote; label: string; lead: string }) {
  return (
    <Alert color="warning" aria-label={label}>
      <Stack gap="xs">
        <Text size="sm">{lead}</Text>
        {note.unplaced.length > 0 ? (
          <>
            <Text size="sm">
              次の定義は観測していません。ほかの定義の記録は続いています。直すと、すぐに観測を始めます。直さなければ、次の記録でも外します。
            </Text>
            <List size="sm" spacing={4}>
              <UnplacedItemList items={note.unplaced} />
            </List>
          </>
        ) : null}
        {note.missing.length > 0 ? (
          <>
            <Text size="sm">次の値は取り出していません。同じ定義のほかの値は記録しています。</Text>
            <List size="sm" spacing={4}>
              {note.missing.map((m) => (
                <List.Item key={m.reason}>
                  {m.reason}（{m.values.join("、")}）
                </List.Item>
              ))}
            </List>
          </>
        ) : null}
        {note.otherFailure ? (
          <Text size="sm">
            記録しているプロセスに、変更を伝えられませんでした。変更は、次の記録から反映されます。原因は「元のエラーを見る」で確かめられます。
          </Text>
        ) : null}
        <ErrorDetail text={note.detail} />
      </Stack>
    </Alert>
  );
}
