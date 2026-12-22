import { Table } from "@mantine/core";

/**
 * 表の、コンポーネントの名前のセル。名前（kube-controller-manager など）はハイフンの位置で折り返せるので、隣の列の
 * 文が長いと2行、3行に分かれて読みにくくなる。折り返さず、文の列のほうを折り返させる。
 */
export function ComponentCell({ name }: { name: string }) {
  return <Table.Td style={{ whiteSpace: "nowrap" }}>{name}</Table.Td>;
}
