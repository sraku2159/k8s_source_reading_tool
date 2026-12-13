import type { Frame } from "../../gen/common/v1/common_pb";

/**
 * フレームの関数がどこのコードか。main はコンポーネントのリポジトリ（Kubernetes、etcd など）の中の関数（要件の
 * 「主要な関数」）、stdlib は標準ライブラリ、vendor はリポジトリの外のモジュール（vendor 配下とモジュールキャッシュ）。
 */
export type FrameOrigin = "main" | "stdlib" | "vendor";

/**
 * Go の関数の名前（例: k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment）から
 * パッケージのパスを返す。型引数（[...]）は除いて読む。パッケージが書かれていない名前（例: syncDeployment）は空。
 */
export function packagePath(fn: string): string {
  const name = fn.split("[", 1)[0] ?? "";
  const slash = name.lastIndexOf("/");
  const dot = name.indexOf(".", slash + 1);
  return dot < 0 ? "" : name.slice(0, dot);
}

/**
 * 標準ライブラリのパッケージか。Go のモジュールのパスは最初の要素にドットを含むので、最初の要素にドットがない
 * パッケージ（runtime、net/http、internal/...、標準ライブラリが vendor に持つ vendor/golang.org/x/... など）を
 * 標準ライブラリとみなす。コンポーネント自身の main パッケージは除く。
 */
export function isStdlibPackage(pkg: string): boolean {
  const first = pkg.split("/", 1)[0] ?? "";
  return first !== "" && first !== "main" && !first.includes(".");
}

/**
 * フレームがどこのコードかを決める。順に次のとおり。
 *
 * 1. 関数のパッケージが標準ライブラリなら stdlib（ファイルのパスの形によらない）。
 * 2. ファイルが絶対パスなら vendor。追跡の実装は、コンポーネントのリポジトリの下のファイルをリポジトリからの
 *    相対パスに直し、外（モジュールキャッシュ、GOROOT）のファイルを絶対パスのまま残す（domain.Frame.File）。
 * 3. 相対パスでも、要素に vendor があるか、モジュールキャッシュの形（要素に @v を含む。-trimpath のビルド）なら vendor。
 * 4. それ以外（ファイルが分からないものを含む）は main。Kubernetes の staging（staging/src/k8s.io/...）と、etcd の
 *    api や client のように同じリポジトリの別のモジュールは、リポジトリの下の相対パスなので main になる。
 */
export function frameOrigin(frame: Pick<Frame, "function" | "file">): FrameOrigin {
  if (isStdlibPackage(packagePath(frame.function))) {
    return "stdlib";
  }
  const file = frame.file.replaceAll("\\", "/");
  if (file.startsWith("/")) {
    return "vendor";
  }
  const parts = file.split("/");
  if (parts.includes("vendor") || parts.some((p) => p.includes("@v"))) {
    return "vendor";
  }
  return "main";
}

/** 関数の流れの1段。depth は呼び出しの深さ（いちばん外の呼び出し元が 0）。 */
export interface FlowFrame {
  frame: Frame;
  origin: FrameOrigin;
  depth: number;
}

/** 関数の流れの区切り。主要な関数は1段ずつ、続いた標準ライブラリと vendor の段は1つの折りたたみにまとめる。 */
export type FlowBlock = { kind: "main"; frame: FlowFrame } | { kind: "folded"; frames: FlowFrame[] };

/**
 * ステップのスタック（先頭が観測した関数、後ろほど呼び出し元）を、呼び出し元から順の関数の流れにする。
 * 主要な関数（main）は1段ずつの区切りにし、あいだに続いた標準ライブラリと vendor の段は1つの折りたたみにまとめる。
 */
export function callFlow(stack: readonly Frame[]): FlowBlock[] {
  const blocks: FlowBlock[] = [];
  stack.toReversed().forEach((frame, depth) => {
    const flow: FlowFrame = { frame, origin: frameOrigin(frame), depth };
    const last = blocks.at(-1);
    if (flow.origin === "main") {
      blocks.push({ kind: "main", frame: flow });
    } else if (last?.kind === "folded") {
      blocks[blocks.length - 1] = { kind: "folded", frames: [...last.frames, flow] };
    } else {
      blocks.push({ kind: "folded", frames: [flow] });
    }
  });
  return blocks;
}

/** 折りたたみに含まれる段の種類の説明（例: 標準ライブラリ 2、vendor 1）。 */
export function describeFolded(frames: readonly FlowFrame[]): string {
  const count = (o: FrameOrigin) => frames.filter((f) => f.origin === o).length;
  const parts = [
    ["標準ライブラリ", count("stdlib")],
    ["vendor", count("vendor")],
  ] as const;
  return parts
    .filter(([, n]) => n > 0)
    .map(([label, n]) => `${label} ${n}`)
    .join("、");
}

/** 関数の名前の短い表示（パッケージのパスの最後の要素から。例: deployment.(*DeploymentController).syncDeployment）。 */
export function shortFunction(fn: string): string {
  const name = fn.split("[", 1)[0] ?? "";
  return fn.slice(name.lastIndexOf("/") + 1);
}

/** 開いた折りたたみの集まりで、i 番目を開け閉めした新しい集まりを返す。 */
export function toggleOpened(opened: ReadonlySet<number>, i: number): Set<number> {
  const next = new Set(opened);
  if (!next.delete(i)) {
    next.add(i);
  }
  return next;
}
