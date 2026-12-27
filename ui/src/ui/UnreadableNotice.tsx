import { Alert, Code, List, Stack, Text } from "@mantine/core";
import { holdsCleanup, unreadableKindName, unreadableTitle } from "../api/unreadable";
import type { Unreadable } from "../gen/ui/v1/ui_pb";
import { ErrorDetail } from "./ErrorDetail";

/**
 * 保存先にあるのに読めないものの知らせ。どれが、どこにあり、なぜ読めないかと、どうすればよいかを出す。読めるものの一覧の上に置き、
 * 読めないものがなければ何も出さない。opened は、一覧ではなく、読めないトレースそのものを開いたページに出すこと（ステップの行だけが
 * 壊れたトレースは、一覧には読めるものとして出るので、止まる片付けの範囲が違う）。
 */
export function UnreadableNotice({ items, opened = false }: { items: readonly Unreadable[]; opened?: boolean }) {
  if (items.length === 0) {
    return null;
  }
  return (
    <Alert color="warning" title={unreadableTitle(items)}>
      <Stack gap="xs">
        <Text size="sm">
          ファイルが壊れているか、このツールが知らない形式か、読む権限がありません。ファイルは消さずに残しています。ほかのものはそのまま使えます。
        </Text>
        <List size="sm" aria-label="読めないもの">
          {items.map((u) => (
            <List.Item key={`${u.kind}/${u.id}`}>
              {unreadableKindName(u.kind)} <Code style={{ overflowWrap: "anywhere" }}>{u.id}</Code>
              {u.path === "" ? null : (
                <>
                  （場所: <Code style={{ overflowWrap: "anywhere" }}>{u.path}</Code>）
                </>
              )}
              <ErrorDetail text={u.error} />
            </List.Item>
          ))}
        </List>
        {opened ? (
          <Text size="sm">
            読めるようになるまで、このトレースを自動で消しません。ゴールに結んであれば、どのスナップショットを残すかを確かめられないので、古いスナップショットも自動で消しません。トレースの一覧にも読めないと出るときは、古いトレースも自動で消しません。
          </Text>
        ) : holdsCleanup(items) ? (
          <Text size="sm">
            どのトレースがゴールに結んであるかを確かめられないので、これがなくなるまで、古いトレースとスナップショットを自動で消しません。取り出したソースも消せません。
          </Text>
        ) : null}
        {items.some((u) => u.kind === "capture") ? (
          <Text size="sm">
            スナップショットの目録の場所は、コンポーネントのコンテナの中のパスです。目録には、取った関数と
            goroutine、止めた時間が入っています。スナップショットが下の一覧にあれば、それらは出せませんが、中身は開けます。要らなければ、一覧から消せます。
          </Text>
        ) : null}
        <Text size="sm">
          バックアップがあれば、同じ場所に戻してください。要らなければ、その場所のファイルやディレクトリを保存先の外に移してください。そのあとでこのページを開き直すと、この知らせは出なくなります。
        </Text>
      </Stack>
    </Alert>
  );
}
