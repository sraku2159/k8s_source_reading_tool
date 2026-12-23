import { Anchor, Stack, Text } from "@mantine/core";
import { useEffect, useState } from "react";
import { Link } from "react-router";
import { Loading } from "../../ui/Loading";
import { sortedStops } from "../breakpoint/breakpoints";
import { useBreakpoints } from "../breakpoint/useBreakpoints";

/**
 * 止まっているコンポーネントがないときに、送信中の表示に、考えられる理由を足すまでの時間（ミリ秒）。ふつうの送信は4〜6秒で
 * 終わるので、それより長くする。
 */
const slowAfterMs = 10_000;

/**
 * 送信中の表示。ブレークポイントで止まっているコンポーネントがあれば、すぐにそれを出す。なければ、応答がしばらく返らない
 * ときに、考えられる理由を足す（どれを待っているかは、バックエンドの応答からは分からない）。
 */
export function SubmittingView() {
  const [slow, setSlow] = useState(false);
  useEffect(() => {
    const timer = setTimeout(() => setSlow(true), slowAfterMs);
    return () => clearTimeout(timer);
  }, []);
  return (
    <Stack gap="xs">
      <Loading>送信中</Loading>
      <WaitingReason slow={slow} />
    </Stack>
  );
}

function WaitingReason({ slow }: { slow: boolean }) {
  const { list, stops } = useBreakpoints();
  // 止まっているものを読み終えるまでは、理由を出さない（あとで別の理由に変わらないように）。
  if (list.state === "loading") {
    return null;
  }
  const components = sortedStops(stops).map((s) => s.component);
  if (components.length === 0 && !slow) {
    return null;
  }
  return (
    <Text size="sm" role="status" aria-label="送信を待っている理由">
      {components.length > 0 ? (
        <>
          {components.join("、")}{" "}
          がブレークポイントで止まっています。送信の処理がそこを通るなら、続きを実行するまで応答は返りません。続きは
          <Anchor component={Link} to="/breakpoints" target="_blank" inherit>
            ブレークポイントのページ（新しいタブ）
          </Anchor>
          で実行できます。
        </>
      ) : (
        "まだ応答がありません。ほかのタブなどから先に送ったものが終わるのを待っているか、コンポーネントの処理に時間がかかっている可能性があります。"
      )}
    </Text>
  );
}
