import { Outlet } from "react-router";

/** 自分では何も表示せず、子のページだけを表示するツリーの節。 */
export function Section() {
  return <Outlet />;
}
