import { useSearchParams } from "react-router";
import { Loading } from "../../ui/Loading";
import { DefinitionsSection } from "./DefinitionsSection";
import { FeaturesView } from "./FeaturesView";
import { useFeatures } from "./useFeatures";
import { FailureAlert } from "../../ui/FailureAlert";

/** 詳しく出すコンポーネントを持つ、URL のクエリの名前。 */
const componentParam = "component";

/**
 * 使える機能の一覧のページ（docs/decisions/0036-dynamic-capabilities.md の「画面に出す一覧」、#844）。どのコンポーネントを
 * 詳しく出しているかは URL に持つ（例: ?component=etcd）。
 */
export function FeaturesPage() {
  const page = useFeatures();
  const [params, setParams] = useSearchParams();
  return (
    <FeaturesView
      list={page.list}
      component={params.get(componentParam) ?? ""}
      checking={page.checking}
      onSelect={(component) => setParams({ [componentParam]: component }, { replace: true })}
      onCheck={page.check}
    >
      <Definitions page={page} />
    </FeaturesView>
  );
}

function Definitions({ page }: { page: ReturnType<typeof useFeatures> }) {
  switch (page.definitions.state) {
    case "loading":
      return <Loading>外の定義を取得中</Loading>;
    case "failed":
      return <FailureAlert failure={page.definitions.failure} />;
    case "loaded":
      return (
        <DefinitionsSection
          report={page.definitions.report}
          reloading={page.reloading}
          error={page.reloadError}
          reloaded={page.reloaded}
          onReload={page.reloadDefinitions}
        />
      );
  }
}
