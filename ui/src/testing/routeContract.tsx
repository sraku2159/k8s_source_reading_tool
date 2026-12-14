import type { Transport } from "@connectrpc/connect";
import { act, cleanup, render } from "@testing-library/react";
import { createMemoryRouter } from "react-router";
import { RouterProvider } from "react-router/dom";
import { afterEach, describe, expect, it } from "vitest";
import { ApiProvider } from "../api/ApiProvider";
import { UiProvider } from "../ui/UiProvider";
import { flattenRoutes, toRouteObjects, urlPattern, type PageRoute } from "../routing";
import { createFakeTransport } from "./fakeApi";

/** URL のパターンの :param を、param の名前から作った値で埋める。 */
export function sampleUrl(pattern: string): string {
  return pattern.replace(/:([A-Za-z0-9_]+)/g, (_, name: string) => `sample-${name}`);
}

/** ルートを開いたときに、最も深く一致するべきルート（index の子があればその子）を返す。 */
function deepestRoute(route: PageRoute): PageRoute {
  return route.children?.find((c) => c.index) ?? route;
}

/** routes の ID が parentId のルートの子の末尾に route を足した、新しいツリーを返す。 */
export function insertRoute(routes: PageRoute[], parentId: string, route: PageRoute): PageRoute[] {
  return routes.map((r) =>
    r.id === parentId
      ? { ...r, children: [...(r.children ?? []), route] }
      : { ...r, children: r.children && insertRoute(r.children, parentId, route) },
  );
}

/**
 * URL を開いたメモリ上のルーターを描画する。ページは transport の偽のサーバーと話す
 * （デフォルトは、どの RPC も空の応答を返し、イベントを流さないサーバー）。
 */
export function renderAt(routes: PageRoute[], url: string, transport: Transport = createFakeTransport()) {
  const router = createMemoryRouter(toRouteObjects(routes), { initialEntries: [url] });
  const view = render(
    <UiProvider>
      <ApiProvider transport={transport}>
        <RouterProvider router={router} />
      </ApiProvider>
    </UiProvider>,
  );
  return { router, view };
}

/**
 * UI のページの追加の契約テスト。ルートの定義のツリーが守るべきことを確かめる。
 * ページを足したツリーも、このテストを通るようにする。
 */
export function runPageRouteContract(name: string, routes: PageRoute[]) {
  describe(`page route contract: ${name}`, () => {
    afterEach(cleanup);
    const all = flattenRoutes(routes);

    it("has unique route IDs", () => {
      const ids = all.map((e) => e.route.id);
      expect(new Set(ids).size).toBe(ids.length);
    });

    it("has well-formed index and path routes", () => {
      for (const { route } of all) {
        if (route.index) {
          expect(route.path, route.id).toBeUndefined();
          expect(route.children, route.id).toBeUndefined();
        } else {
          expect(route.path, route.id).toBeTruthy();
        }
      }
    });

    it("gives every page a distinct URL", () => {
      const urls = all.filter((e) => deepestRoute(e.route) === e.route).map((e) => urlPattern(e.path));
      expect(new Set(urls).size).toBe(urls.length);
    });

    for (const { route, path } of all) {
      it(`opens ${route.id} at its URL with a breadcrumb`, async () => {
        const url = sampleUrl(urlPattern(path));
        const { router, view } = renderAt(routes, url);
        await act(async () => {});
        const matches = router.state.matches;
        expect(router.state.errors).toBeNull();
        expect(matches.at(-1)?.route.id).toBe(deepestRoute(route).id);
        const current = view.getByRole("navigation", { name: "パンくず" }).querySelector('[aria-current="page"]');
        const expected = deepestRoute(route).crumb(matches.at(-1)?.params ?? {});
        expect(current?.textContent).toBe(expected);
      });
    }
  });
}
