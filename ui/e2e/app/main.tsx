// ブラウザのテスト用の入口。本物の入口（src/main.tsx）と同じページを、フェイクのバックエンドにつないで出す。
// バックエンドを立てずに済むよう、通り道は createFakeTransport（ブラウザの中で応答する）にする。
// テスト用の HTML は1つのファイルなので、ルートは URL のハッシュに持つ（例: index.html#/snapshots?frame=1）。
// メモリーに持つと URL が変わらず、テストの toHaveURL でページを移ったことを確かめられないため（#664）。
// 始めるページは ?route= で選び（例: ?route=/breakpoints）、なければデータの送信のページから始める（startHash.ts）。
import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { createHashRouter } from "react-router";
import { RouterProvider } from "react-router/dom";
import { ApiProvider } from "../../src/api/ApiProvider";
import { routes } from "../../src/routes";
import { toRouteObjects } from "../../src/routing";
import { createFakeTransport } from "../../src/testing/fakeApi";
import { UiProvider } from "../../src/ui/UiProvider";
import { fakeServices } from "./fakeServices";
import { startHash } from "./startHash";

// ハッシュのルーターは今の URL のハッシュから始めるので、作る前にハッシュを置く。
const hash = startHash(window.location.search, window.location.hash);
if (hash !== window.location.hash) {
  window.history.replaceState(null, "", hash);
}
const router = createHashRouter(toRouteObjects(routes));
const transport = createFakeTransport(fakeServices());

const root = document.getElementById("root");
if (!root) {
  throw new Error("#root is missing in index.html");
}
createRoot(root).render(
  <StrictMode>
    <UiProvider>
      <ApiProvider transport={transport}>
        <RouterProvider router={router} />
      </ApiProvider>
    </UiProvider>
  </StrictMode>,
);
