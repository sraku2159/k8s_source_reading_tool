import { describe, expect, it } from "vitest";
import { componentPagePath, componentPages } from "./componentPageLinks";

describe("componentPagePath", () => {
  it.each([
    [".", "/components/kube-apiserver"],
    ["feature-gates", "/components/kube-apiserver/feature-gates"],
    ["logs", "/components/kube-apiserver/logs"],
  ])("puts %s under the component", (to, want) => {
    expect(componentPagePath("kube-apiserver", to)).toBe(want);
  });

  it("escapes the component name", () => {
    expect(componentPagePath("a/b", ".")).toBe("/components/a%2Fb");
  });

  it("starts with the settings page", () => {
    expect(componentPages[0]).toEqual({ to: ".", label: "設定値", end: true });
  });
});
