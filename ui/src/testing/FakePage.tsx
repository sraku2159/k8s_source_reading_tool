import { useParams } from "react-router";

/** 試験用のページ（偽の実装）。ツリーの途中に足して、ページの追加の受入条件を確かめる。 */
export function FakePage() {
  const { traceId } = useParams();
  return <p>試験用のページ: {traceId}</p>;
}
