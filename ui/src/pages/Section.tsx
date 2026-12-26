import { Outlet } from "react-router";

/** 自分では何も表示せず、子のページだけを表示するツリーのノード。 */
export function Section() {
  return <Outlet />;
}
