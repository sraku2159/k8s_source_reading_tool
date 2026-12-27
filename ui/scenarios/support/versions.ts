// 参照先を変えて起動するシナリオの部品。別のリポジトリと手元の作業ツリーは、Mac のファイルを書き換えずに済むように、
// バックエンドのコンテナが持つ Kubernetes と etcd のクローンから、共有ボリュームの中に作る。
import { createHash } from "node:crypto";
import path from "node:path";
import { expect, type APIRequestContext } from "@playwright/test";
import { call } from "./api";
import { waitRunning } from "./cluster";
import { callWhenIdle, execInBox, listSources } from "./component";
import { kubeSourceBox } from "./env";
import { testName } from "./page";
import { rpc } from "./rpc";

/** 参照先の指定（kaidoku.common.v1.SourceSpec）。 */
export interface SourceSpecJson {
  location?: string;
  ref?: string;
  workingTree?: boolean;
}

/** 起動の指定（StartClusterRequest のうち、シナリオが使うもの）。 */
export interface StartJson {
  pins?: Record<string, SourceSpecJson>;
  componentPins?: Record<string, SourceSpecJson>;
  resetData?: boolean;
}

const inBox = (...args: string[]) => execInBox(kubeSourceBox, args).trim();

/** いま動いている Kubernetes 全体の参照先（kube-apiserver のもの）。起動し直して元に戻すのに使う。 */
export async function runningKubernetes(request: APIRequestContext): Promise<SourceSpecJson> {
  const spec = (await listSources(request)).get("kube-apiserver")?.build?.resolved?.spec;
  expect(spec?.ref ?? "", "kube-apiserver の参照先").not.toBe("");
  return { location: spec?.location, ref: spec?.ref };
}

/** API で起動し、すべてのコンポーネントが動くまで待つ。画面では、場所（location）と作業ツリーを指定できない。 */
export async function startWith(request: APIRequestContext, start: StartJson): Promise<void> {
  await callWhenIdle(request, rpc("ClusterService", "StartCluster", start));
  await waitRunning(request);
}

/** component のビルドに使ったソースの、コミットと、取り出した先のディレクトリ（作業用のディレクトリ）と、そのクローン。 */
async function checkout(request: APIRequestContext, component: string) {
  const build = (await listSources(request)).get(component)?.build;
  const commit = build?.resolved?.commit ?? "";
  // 取り出したディレクトリは <作業用のディレクトリ>/source/<ソース>/<コミット>。
  const dir = build?.dir ?? "";
  expect(path.posix.basename(dir), `${component} のソースのディレクトリ`).toBe(commit);
  const workDir = path.posix.resolve(dir, "../../..");
  const clones = path.posix.join(workDir, "repositories/repos");
  const clone = inBox("ls", clones)
    .split("\n")
    .map((name) => path.posix.join(clones, name))
    .find(
      (c) => inBox("sh", "-c", 'git -C "$1" cat-file -e "$2" 2>/dev/null && echo yes || true', "-", c, commit) !== "",
    );
  expect(clone, `${commit} を持つクローン（${clones}）`).toBeDefined();
  return { commit, workDir, clone: clone as string };
}

/** 片付けの付いた、シナリオが作ったディレクトリ。 */
export interface MadeDir {
  dir: string;
  remove: () => void;
}

/**
 * component と同じコミットのファイルを持つ、別のリポジトリ（履歴は1コミットだけ、ブランチは check9）を作る。オブジェクトは元の
 * クローンのものを使うので、ディレクトリはほとんど増えない。
 */
export async function makeFork(
  request: APIRequestContext,
  component: string,
): Promise<MadeDir & { branch: string; commit: string }> {
  const { commit, workDir, clone } = await checkout(request, component);
  const dir = path.posix.join(workDir, `${testName("fork")}.git`);
  const branch = "check9";
  const made = inBox(
    "sh",
    "-ec",
    `git init -q --bare "$1"
     echo "$2/objects" > "$1/objects/info/alternates"
     c=$(git -C "$1" -c user.name=check9 -c user.email=check9@example.invalid commit-tree -m check9 "$3^{tree}")
     git -C "$1" update-ref "refs/heads/$4" "$c"
     echo "$c"`,
    "-",
    dir,
    clone,
    commit,
    branch,
  );
  expect(made).toMatch(/^[0-9a-f]{40}$/);
  // 起動すると、kaidoku-dev がこのリポジトリのクローンも作る（名前は場所の SHA-256 の頭。gitrepo.CachePath）。
  const copied = path.posix.join(
    path.posix.dirname(clone),
    `${createHash("sha256").update(dir).digest("hex").slice(0, 16)}.git`,
  );
  return { dir, branch, commit: made, remove: () => inBox("rm", "-rf", "--", dir, copied) };
}

/** component と同じコミットの作業ツリーを、共有ボリュームに作る（git worktree）。 */
export async function makeWorkingTree(
  request: APIRequestContext,
  component: string,
): Promise<MadeDir & { commit: string }> {
  const { commit, workDir, clone } = await checkout(request, component);
  const dir = path.posix.join(workDir, testName("tree"));
  inBox("git", "-C", clone, "worktree", "add", "--quiet", "--detach", dir, commit);
  return { dir, commit, remove: () => inBox("git", "-C", clone, "worktree", "remove", "--force", dir) };
}

/** dir のファイル file の、after を含む最初の行のあとに line を1行足す。 */
export function addLine(dir: string, file: string, after: string, line: string): void {
  const at = path.posix.join(dir, file);
  const n = inBox("grep", "-n", "-m1", "-F", "--", after, at).split(":")[0];
  expect(Number(n), `${at} に ${after} がない`).toBeGreaterThan(0);
  inBox("sed", "-i", `${n}a\\${line}`, at);
}

/** ディスクのページの1行（kaidoku.ui.v1.DiskVersion のうち、シナリオが使うもの）。 */
export interface DiskVersionJson {
  source: string;
  commit: string;
  tags?: string[];
  sourceBytes?: string;
  cacheBytes?: string;
  components?: string[];
  keep?: string;
}

/** 取り出したソースのバージョンの一覧。大きさを数え直すので、数十秒かかることがある。 */
export async function diskVersions(request: APIRequestContext): Promise<DiskVersionJson[]> {
  const res = await call<{ versions?: DiskVersionJson[] }>(request, rpc("DiskService", "GetDiskUsage"));
  return res.versions ?? [];
}

/** before になく、いまは使っていないバージョンを、ソースごと消す（シナリオがディスクに残したものの片付け）。 */
export async function removeNewVersions(request: APIRequestContext, before: ReadonlySet<string>): Promise<void> {
  const removals = (await diskVersions(request))
    .filter((v) => !before.has(v.commit) && (v.keep ?? "") === "")
    .map((v) => ({ kind: "source", source: v.source, commit: v.commit }));
  if (removals.length > 0) {
    await call(request, rpc("DiskService", "RemoveDiskVersions", { removals }));
  }
}
