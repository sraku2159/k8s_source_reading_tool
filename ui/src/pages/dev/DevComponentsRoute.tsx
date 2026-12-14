import { lazy, Suspense } from "react";
import { Loading } from "../component/Loading";

// 開発者だけが開くページで、ほかのページが使わない部品（Modal、Tabs など）を多く含むので、開いたときに読む。
const ComponentGalleryPage = lazy(() =>
  import("./ComponentGalleryPage").then((m) => ({ default: m.ComponentGalleryPage })),
);

/** 部品の一覧のページ（/dev/components）のルートの部品。ページを読み込むあいだは、そのことを出す。 */
export function DevComponentsRoute() {
  return (
    <Suspense fallback={<Loading>部品の一覧を読み込み中</Loading>}>
      <ComponentGalleryPage />
    </Suspense>
  );
}
