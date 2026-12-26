import { List } from "@mantine/core";
import { ErrorDetail } from "../../ui/ErrorDetail";
import type { UnplacedItem } from "./unplacedProbes";

/**
 * 観測しない定義の、ID、位置、理由の行と、開くと見られる元のエラー。List の中に置く。同じ定義が、観測しなかった期間ごとに並ぶことが
 * ある。
 */
export function UnplacedItemList({ items }: { items: UnplacedItem[] }) {
  return items.map((item, i) => (
    <List.Item key={`${item.id}-${i}`} style={{ overflowWrap: "anywhere" }}>
      {item.id}（{item.where}）: {item.reason}
      <ErrorDetail text={item.detail} />
    </List.Item>
  ));
}
