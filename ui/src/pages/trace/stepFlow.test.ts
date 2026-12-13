import { create } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import { FrameSchema, type Frame } from "../../gen/common/v1/common_pb";
import {
  callFlow,
  describeFolded,
  frameOrigin,
  isStdlibPackage,
  packagePath,
  shortFunction,
  toggleOpened,
  type FlowBlock,
} from "./stepFlow";

const frame = (fn: string, file = "", line = 0n): Frame => create(FrameSchema, { function: fn, file, line });

describe("packagePath", () => {
  it.each([
    [
      "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment",
      "k8s.io/kubernetes/pkg/controller/deployment",
    ],
    ["net/http.(*conn).serve", "net/http"],
    ["runtime.goexit", "runtime"],
    ["main.main", "main"],
    ["go.etcd.io/etcd/server/v3/etcdserver.(*EtcdServer).Txn", "go.etcd.io/etcd/server/v3/etcdserver"],
    ["k8s.io/client-go/tools/cache.(*sharedIndexInformer).Run.func1", "k8s.io/client-go/tools/cache"],
    ["k8s.io/utils/x.Map[go.shape.struct { a/b.c }].Get", "k8s.io/utils/x"],
    ["syncDeployment", ""],
    ["", ""],
  ])("%s -> %s", (fn, want) => {
    expect(packagePath(fn)).toBe(want);
  });
});

describe("isStdlibPackage", () => {
  it.each([
    ["runtime", true],
    ["net/http", true],
    ["internal/poll", true],
    ["vendor/golang.org/x/net/http2/hpack", true],
    ["main", false],
    ["", false],
    ["k8s.io/kubernetes/pkg/controller", false],
    ["github.com/spf13/cobra", false],
  ])("%s -> %s", (pkg, want) => {
    expect(isStdlibPackage(pkg)).toBe(want);
  });
});

describe("frameOrigin", () => {
  it.each([
    // コンポーネントのリポジトリの中（リポジトリからの相対パス）。
    [
      "kubernetes の関数",
      "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment",
      "pkg/controller/deployment/deployment_controller.go",
      "main",
    ],
    [
      "kubernetes の staging",
      "k8s.io/client-go/util/workqueue.(*Typed[...]).Get",
      "staging/src/k8s.io/client-go/util/workqueue/queue.go",
      "main",
    ],
    [
      "etcd の同じリポジトリの別のモジュール",
      "go.etcd.io/etcd/api/v3/etcdserverpb.(*kVClient).Txn",
      "api/etcdserverpb/rpc.pb.go",
      "main",
    ],
    ["コンポーネントの main パッケージ", "main.main", "cmd/kube-apiserver/apiserver.go", "main"],
    ["ファイルが分からない関数", "syncDeployment", "", "main"],
    // 標準ライブラリ（ファイルのパスの形によらない）。
    ["GOROOT の絶対パス", "runtime.goexit", "/usr/local/go/src/runtime/asm_arm64.s", "stdlib"],
    ["GOROOT の相対パス", "runtime.main", "src/runtime/proc.go", "stdlib"],
    ["ファイルのない標準ライブラリ", "net/http.(*conn).serve", "", "stdlib"],
    [
      "標準ライブラリが vendor に持つパッケージ",
      "vendor/golang.org/x/net/http2/hpack.(*Decoder).Write",
      "/usr/local/go/src/vendor/golang.org/x/net/http2/hpack/hpack.go",
      "stdlib",
    ],
    // vendor（リポジトリの外のモジュール）。
    ["kubernetes の vendor 配下", "k8s.io/klog/v2.(*loggingT).output", "vendor/k8s.io/klog/v2/klog.go", "vendor"],
    [
      "vendor 配下の github.com",
      "github.com/spf13/cobra.(*Command).execute",
      "vendor/github.com/spf13/cobra/command.go",
      "vendor",
    ],
    [
      "モジュールキャッシュの絶対パス",
      "google.golang.org/grpc.(*Server).handleStream",
      "/root/go/pkg/mod/google.golang.org/grpc@v1.72.0/server.go",
      "vendor",
    ],
    [
      "-trimpath のビルドのモジュールキャッシュ",
      "go.uber.org/zap.(*Logger).Info",
      "go.uber.org/zap@v1.27.0/logger.go",
      "vendor",
    ],
  ])("%s", (_, fn, file, want) => {
    expect(frameOrigin({ function: fn, file })).toBe(want);
  });
});

/** 区切りを、主要な関数は関数の名前、折りたたみは [名前, ...] にした形。 */
const shape = (blocks: FlowBlock[]) =>
  blocks.map((b) => (b.kind === "main" ? b.frame.frame.function : b.frames.map((f) => f.frame.function)));

describe("callFlow", () => {
  it("orders from the outermost caller and folds consecutive stdlib and vendor frames into one block", () => {
    // スタックは先頭が観測した関数で、後ろほど呼び出し元。
    const stack = [
      frame(
        "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment",
        "pkg/controller/deployment/deployment_controller.go",
        590n,
      ),
      frame(
        "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).processNextWorkItem",
        "pkg/controller/deployment/deployment_controller.go",
        500n,
      ),
      frame(
        "k8s.io/apimachinery/pkg/util/wait.BackoffUntil.func1",
        "staging/src/k8s.io/apimachinery/pkg/util/wait/backoff.go",
        226n,
      ),
      frame("github.com/x/y.Do", "vendor/github.com/x/y/y.go", 3n),
      frame("sync.(*Once).Do", "/usr/local/go/src/sync/once.go", 50n),
      frame(
        "k8s.io/kubernetes/cmd/kube-controller-manager/app.Run",
        "cmd/kube-controller-manager/app/controllermanager.go",
        10n,
      ),
      frame("runtime.goexit", "/usr/local/go/src/runtime/asm_arm64.s", 1223n),
    ];
    const blocks = callFlow(stack);
    expect(shape(blocks)).toEqual([
      ["runtime.goexit"],
      "k8s.io/kubernetes/cmd/kube-controller-manager/app.Run",
      ["sync.(*Once).Do", "github.com/x/y.Do"],
      "k8s.io/apimachinery/pkg/util/wait.BackoffUntil.func1",
      "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).processNextWorkItem",
      "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment",
    ]);
    // 深さは呼び出し元からの段の数。
    const folded = blocks[2];
    expect(folded?.kind === "folded" ? folded.frames.map((f) => [f.depth, f.origin]) : []).toEqual([
      [2, "stdlib"],
      [3, "vendor"],
    ]);
    const last = blocks.at(-1);
    expect(last?.kind === "main" ? last.frame.depth : -1).toBe(6);
  });

  it("returns no blocks for an empty stack, and does not change the stack", () => {
    expect(callFlow([])).toEqual([]);
    const stack = [frame("a.b/c.F"), frame("runtime.goexit")];
    const copy = [...stack];
    callFlow(stack);
    expect(stack).toEqual(copy);
  });

  it("keeps a stack of only main frames unfolded", () => {
    expect(shape(callFlow([frame("Txn", "server.go"), frame("main.main", "main.go")]))).toEqual(["main.main", "Txn"]);
  });
});

describe("describeFolded", () => {
  it("counts each origin that appears", () => {
    const flow = callFlow([frame("runtime.a"), frame("github.com/x.F", "/m/x.go"), frame("runtime.b")]);
    const folded = flow[0];
    expect(folded?.kind === "folded" ? describeFolded(folded.frames) : "").toBe("標準ライブラリ 2、vendor 1");
    const onlyStd = callFlow([frame("runtime.a")])[0];
    expect(onlyStd?.kind === "folded" ? describeFolded(onlyStd.frames) : "").toBe("標準ライブラリ 1");
  });
});

describe("shortFunction", () => {
  it.each([
    [
      "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment",
      "deployment.(*DeploymentController).syncDeployment",
    ],
    ["runtime.goexit", "runtime.goexit"],
    ["k8s.io/utils/x.Map[go.shape.struct { a/b.c }].Get", "x.Map[go.shape.struct { a/b.c }].Get"],
    ["", ""],
  ])("%s -> %s", (fn, want) => {
    expect(shortFunction(fn)).toBe(want);
  });
});

describe("toggleOpened", () => {
  it("opens and closes without changing the given set", () => {
    const none = new Set<number>();
    const one = toggleOpened(none, 1);
    expect([...one]).toEqual([1]);
    expect([...none]).toEqual([]);
    expect([...toggleOpened(one, 1)]).toEqual([]);
    expect([...toggleOpened(one, 3)].sort()).toEqual([1, 3]);
  });
});
