import type { ComponentType } from "react";
import type { Params, RouteObject } from "react-router";

/**
 * UI のページを1つ組み込むためのルートの定義（拡張点: UI のページの追加）。
 * ページを足すときは、ページの部品と、このルートの定義を1つずつ足す。
 */
export interface PageRoute {
  /** ルートの ID。ツリーの中で重ならないようにする。 */
  id: string;
  /** 親からのパスの一部。index のルートでは指定しない。 */
  path?: string;
  /** 親のパスそのものに表示するページなら true。 */
  index?: boolean;
  /** ページの部品。子のルートを持つなら <Outlet /> で子のページを表示する。 */
  Component: ComponentType;
  /**
   * ゴールの一覧に出す、このページで読み手がしていること。「トレース T を読む」のように動詞で終える。
   * 親と同じ URL のページ（index）では、親のゴールの代わりにこちらを出す。
   */
  goal: (params: Params) => string;
  children?: PageRoute[];
}

/** ルートの定義のツリーを React Router のルートに直す。 */
export function toRouteObjects(routes: PageRoute[]): RouteObject[] {
  return routes.map((r): RouteObject => {
    const handle = { goal: r.goal };
    if (r.index) {
      return { id: r.id, index: true, Component: r.Component, handle };
    }
    return {
      id: r.id,
      path: r.path,
      Component: r.Component,
      handle,
      children: r.children ? toRouteObjects(r.children) : undefined,
    };
  });
}

/** ツリーを深さ優先でたどり、ルートと、根からそのルートまでの経路を返す。 */
export function flattenRoutes(
  routes: PageRoute[],
  ancestors: PageRoute[] = [],
): { route: PageRoute; path: PageRoute[] }[] {
  return routes.flatMap((r) => {
    const path = [...ancestors, r];
    return [{ route: r, path }, ...flattenRoutes(r.children ?? [], path)];
  });
}

/** 根からの経路をつないだ URL のパターン（例: /components/:component/logs）を返す。 */
export function urlPattern(path: PageRoute[]): string {
  const parts = path.flatMap((r) => (r.index || !r.path ? [] : [r.path]));
  const joined = parts.join("/").replace(/\/+/g, "/");
  return joined.startsWith("/") ? joined : `/${joined}`;
}
