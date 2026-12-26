import { Alert, Anchor, List, Stack, Text } from "@mantine/core";
import type { Loadable } from "../../api/loadable";
import type { VersionSkew } from "../../gen/ui/v1/ui_pb";
import { ErrorDetail } from "../../ui/ErrorDetail";
import { describeSkew, describeUnknownSkew, skewNotice, skewPolicyUrl } from "./versionSkew";

/**
 * 公式の version skew policy から外れる組み合わせと、比べられなかった組み合わせの知らせ（#841）。どちらもなければ何も出さない。
 * 知らせるだけで、起動のボタンは止めない。
 */
export function VersionSkewAlert({ skew }: { skew: Loadable<{ results: readonly VersionSkew[] }> }) {
  if (skew.state === "failed") {
    return (
      <div>
        <Text size="sm" c="dimmed">
          バージョンの組み合わせを調べられませんでした。
        </Text>
        <ErrorDetail text={skew.message} />
      </div>
    );
  }
  const notice = skew.state === "loaded" ? skewNotice(skew.results) : undefined;
  if (notice === undefined) {
    return null;
  }
  const { outside, unknown } = notice;
  return (
    <Alert
      color={outside.length > 0 ? "warning" : "neutral"}
      title={
        outside.length > 0
          ? "公式の範囲から外れるバージョンの組み合わせ"
          : "公式の範囲と比べられないバージョンの組み合わせ"
      }
    >
      <Stack gap="xs">
        {outside.length > 0 ? <Items items={outside.map(describeSkew)} /> : null}
        {unknown.length > 0 ? (
          <>
            {outside.length > 0 ? <Text size="sm">次の組み合わせは比べられません。</Text> : null}
            <Items items={unknown.map(describeUnknownSkew)} />
          </>
        ) : null}
        <Text size="sm">
          起動は止めません。範囲から外れると、起動に失敗したり、一部の処理が動かなかったりすることがあります。範囲は、Kubernetes
          の公式の{" "}
          <Anchor href={skewPolicyUrl} target="_blank" rel="noopener noreferrer" inherit>
            Version Skew Policy
          </Anchor>{" "}
          で決まっています。
        </Text>
      </Stack>
    </Alert>
  );
}

function Items({ items }: { items: readonly string[] }) {
  return (
    <List size="sm">
      {items.map((text) => (
        <List.Item key={text}>{text}</List.Item>
      ))}
    </List>
  );
}
