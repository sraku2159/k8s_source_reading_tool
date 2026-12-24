import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import { ComponentPreviewSchema } from "../../gen/ui/v1/ui_pb";
import { withReset } from "./changedOptions";

const component = (init: MessageInitShape<typeof ComponentPreviewSchema>) =>
  create(ComponentPreviewSchema, { component: "kube-proxy", ...init });

describe("withReset", () => {
  it.each([
    ["reuse", "same"],
    // 設定値が変わるので、起動のときに調べるコミットが前のビルドと同じでも、ビルドする。
    ["undecided", "moving"],
    ["undecided", "follows"],
  ])("builds a %s (%s) component whose settings go back to the default", (build, reason) => {
    const got = withReset([component({ build, reason })], ["kube-proxy"]);
    expect(got.map((c) => [c.build, c.reason])).toEqual([["build", "settings"]]);
  });

  it("keeps the reason of a component that is built anyway, and leaves the others as they are", () => {
    const list = [component({ build: "build", reason: "changed" }), component({ component: "etcd", build: "reuse" })];
    expect(withReset(list, ["kube-proxy"])).toEqual(list);
  });
});
