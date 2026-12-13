// ブラウザのテスト用の入口。本物の入口（src/main.tsx）と同じページを、偽のバックエンドにつないで出す。
// バックエンドを立てずに済むよう、通り道は createFakeTransport（ブラウザの中で応答する）にする。
// URL はテスト用の HTML のものなので、ルーターはメモリーに持ち、データの送信のページから始める。
import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { createMemoryRouter } from "react-router";
import { RouterProvider } from "react-router/dom";
import { ApiProvider } from "../../src/api/ApiProvider";
import { routes } from "../../src/routes";
import { toRouteObjects } from "../../src/routing";
import { createFakeTransport } from "../../src/testing/fakeApi";
import { fakeObjects } from "./fakeBackend";

const router = createMemoryRouter(toRouteObjects(routes), { initialEntries: ["/submit"] });
const transport = createFakeTransport({ objects: fakeObjects });

const root = document.getElementById("root");
if (!root) {
  throw new Error("#root is missing in index.html");
}
createRoot(root).render(
  <StrictMode>
    <ApiProvider transport={transport}>
      <RouterProvider router={router} />
    </ApiProvider>
  </StrictMode>,
);
