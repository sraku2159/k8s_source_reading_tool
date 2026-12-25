import { describe, expect, it } from "vitest";
import { compileErrors } from "./compileErrors";

const log = (...texts: string[]) => texts.map((text) => ({ text }));

describe("compileErrors", () => {
  it("picks the compile errors of the last build out of the lines make adds", () => {
    // Mac の9回目の確認で、書き換えのビルドが失敗したときのログ。
    const lines = log(
      "$ cd /src && make all WHAT=cmd/kube-controller-manager",
      "old.go:1:1: undefined: earlier",
      "$ cd /src && make all WHAT=cmd/kube-controller-manager",
      "+++ [1225 05:26:01] Building go targets for linux/arm64",
      "# k8s.io/kubernetes/pkg/controller/deployment",
      "pkg/controller/deployment/deployment_controller.go:211:9: undefined: check9NoSuchFunction",
      "!!! [1225 05:26:45] Call tree:",
      "!!! [1225 05:26:45]  1: /src/hack/lib/golang.sh:850 kube::golang::build_some_binaries(...)",
      "make: *** [Makefile:97: all] Error 1",
      "build failed: build command: exit status 2",
    );
    expect(compileErrors(lines)).toEqual([
      {
        place: "pkg/controller/deployment/deployment_controller.go:211:9",
        message: "undefined: check9NoSuchFunction",
      },
    ]);
  });

  it("keeps the indented lines that belong to an error", () => {
    const lines = log(
      "$ go build",
      "a.go:3:4: not enough arguments in call to f",
      "\thave ()",
      "\twant (int)",
      "# next",
    );
    expect(compileErrors(lines)).toEqual([
      { place: "a.go:3:4", message: "not enough arguments in call to f\n\thave ()\n\twant (int)" },
    ]);
  });

  it("returns nothing when the build failed for another reason", () => {
    expect(compileErrors(log("$ go build", "go: downloading failed", "build failed: exit status 1"))).toEqual([]);
  });
});
