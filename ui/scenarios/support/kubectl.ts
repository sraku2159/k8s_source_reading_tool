// kubectl でクラスタの中身を確かめる部品。kube-apiserver は Mac に出していないので、admin の kubeconfig を
// コンテナから一時ディレクトリにコピーし、kubectl のイメージをコンテナと同じネットワークで動かす（experiments/mac-up の kc と同じ）。
import { execFileSync } from "node:child_process";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { kubeNetwork, kubeSourceBox, kubectlImage } from "./env";

const kubeDir = "/var/lib/kaidoku/kube";
const files = ["admin.kubeconfig", "admin.crt", "admin.key"];

let copied: string | undefined;

/** admin の kubeconfig をコピーした一時ディレクトリ。初めて呼んだときにコピーする。 */
function kubeconfigDir(): string {
  if (copied === undefined) {
    const dir = mkdtempSync(join(tmpdir(), "kaidoku-scenarios-"));
    for (const f of files) {
      execFileSync("docker", ["cp", `${kubeSourceBox}:${kubeDir}/${f}`, join(dir, f)]);
    }
    copied = dir;
    // admin の鍵のコピーを残さない。後片付けを呼ばないシナリオでも、プロセスが終わるときに消す。
    process.once("exit", cleanupKubeconfig);
  }
  return copied;
}

/** コピーした kubeconfig を消す。シナリオの最後に呼ぶ。 */
export function cleanupKubeconfig(): void {
  if (copied !== undefined) {
    rmSync(copied, { recursive: true, force: true });
    copied = undefined;
  }
}

/** kubectl を動かし、標準出力を返す。input は標準入力に渡す（apply -f - など）。失敗すれば投げる。 */
export function kubectl(args: readonly string[], input?: string): string {
  return execFileSync(
    "docker",
    [
      "run",
      "--rm",
      "-i",
      "--network",
      kubeNetwork,
      "-v",
      `${kubeconfigDir()}:${kubeDir}:ro`,
      "-e",
      `KUBECONFIG=${kubeDir}/admin.kubeconfig`,
      kubectlImage,
      ...args,
    ],
    { input, encoding: "utf8" },
  );
}
