import type { Settings } from "../../gen/common/v1/common_pb";
import type { ComponentPreview } from "../../gen/ui/v1/ui_pb";

/** 変えてある設定値を、コンポーネントに渡す起動オプションの形で、名前の順に並べる（例: --proxy-mode=nftables）。 */
export function changedOptions(settings: Pick<Settings, "flags" | "featureGates"> | undefined): string[] {
  const flags = Object.entries(settings?.flags ?? {}).sort(byName);
  const gates = Object.entries(settings?.featureGates ?? {}).sort(byName);
  return [
    ...flags.map(([name, value]) => `--${name}=${value}`),
    ...(gates.length > 0 ? [`--feature-gates=${gates.map(([name, on]) => `${name}=${on}`).join(",")}`] : []),
  ];
}

function byName([a]: [string, unknown], [b]: [string, unknown]): number {
  return a < b ? -1 : a > b ? 1 : 0;
}

/**
 * reset のコンポーネントの設定値をデフォルトに戻すときの見込み。設定値が変わるので、前のビルドと同じコミットでも、起動のときに
 * 決まるコミットが前のビルドと同じでも、ビルドし直す（usecase.Cluster.Start）。
 */
export function withReset(components: readonly ComponentPreview[], reset: readonly string[]): ComponentPreview[] {
  return components.map((c) =>
    c.build !== "build" && reset.includes(c.component) ? { ...c, build: "build", reason: "settings" } : c,
  );
}
