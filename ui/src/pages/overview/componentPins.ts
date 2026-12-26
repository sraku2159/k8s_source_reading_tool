import type { Component, ComponentSource } from "../../gen/ui/v1/ui_pb";

/** コンポーネントごとに指定するバージョン。コンポーネントの名前から参照先（タグ、ブランチ、コミット）へ。空白だけなら指定なし。 */
export type ComponentPins = Readonly<Record<string, string>>;

/** そのコンポーネントだけに指定した参照先を使ったことを表す PreparedSource.rule（domain.SourceComponentPinned）。 */
export const componentPinnedRule = "component-pinned";

/**
 * 最後の起動でコンポーネントごとに指定したバージョン（ListSources の参照先）。作業ツリーは入れない。いまのコンポーネントの一覧
 * components を渡すと、そこにないもの（最後の起動のあとに定義から外したもの）も入れない。一覧をまだ読めていなければ（空）、除かない。
 */
export function startedPins(
  sources: readonly ComponentSource[],
  components: readonly Pick<Component, "name">[] = [],
): ComponentPins {
  const removed = (name: string) => components.length > 0 && !components.some((c) => c.name === name);
  const pins: Record<string, string> = {};
  for (const { component, source } of sources) {
    const spec = source?.build?.resolved?.spec;
    if (source?.rule === componentPinnedRule && spec && !spec.workingTree && !removed(component)) {
      pins[component] = spec.ref;
    }
  }
  return pins;
}

/** 空白を除き、指定のないコンポーネントを外したもの。 */
export function writtenPins(pins: ComponentPins): ComponentPins {
  return Object.fromEntries(
    Object.entries(pins)
      .map(([name, ref]) => [name, ref.trim()] as const)
      .filter(([, ref]) => ref !== ""),
  );
}

/** 別のバージョンにするコンポーネントを1行で表す（例: kube-controller-manager は v1.35.0、etcd は v3.5.0）。なければ undefined。 */
export function describePins(pins: ComponentPins): string | undefined {
  const written = Object.entries(writtenPins(pins));
  return written.length === 0 ? undefined : written.map(([name, ref]) => `${name} は ${ref}`).join("、");
}

/**
 * コンポーネント name の入力が空のときに薄く出す文。依存の情報に従うコンポーネント（etcd）は、最後の起動で従った
 * バージョンを添える。
 */
export function pinPlaceholder(name: string, sources: readonly ComponentSource[]): string {
  const expected = sources.find((s) => s.component === name)?.source?.dependency?.expected?.ref;
  return expected
    ? `空なら Kubernetes のバージョンに合わせる（最後の起動では ${expected}）`
    : "空なら Kubernetes のバージョンに合わせる";
}
