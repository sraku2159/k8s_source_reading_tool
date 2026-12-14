// ブラウザのテスト用の入口。本物の入口（src/main.tsx）と同じページを、偽のバックエンドにつないで出す。
// バックエンドを立てずに済むよう、通り道は createFakeTransport（ブラウザの中で応答する）にする。
// URL はテスト用の HTML のものなので、ルーターはメモリーに持つ。始めるページは ?route= で選び（例:
// ?route=/breakpoints）、なければデータの送信のページから始める。
import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { createMemoryRouter } from "react-router";
import { RouterProvider } from "react-router/dom";
import { ApiProvider } from "../../src/api/ApiProvider";
import { routes } from "../../src/routes";
import { toRouteObjects } from "../../src/routing";
import { createFakeTransport } from "../../src/testing/fakeApi";
import { UiProvider } from "../../src/ui/UiProvider";
import { fakeServices } from "./fakeServices";

const start = new URLSearchParams(window.location.search).get("route") ?? "/submit";
const router = createMemoryRouter(toRouteObjects(routes), { initialEntries: [start] });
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
