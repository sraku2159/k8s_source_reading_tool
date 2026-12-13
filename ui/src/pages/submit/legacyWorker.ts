// monaco-yaml 5.5.1 が使う monaco-worker-manager 2.0.1 は、monaco-editor 0.52 までの形で
// monaco.editor.createWebWorker({ moduleId, label, createData }) を呼ぶ。monaco-editor 0.53 からは、この関数は
// 作った worker を受け取る形（{ worker, host, keepIdleModels }）に変わり、古い形で呼ぶと yaml.worker が作られず、
// ホバーの説明もスキーマの補完も出ない（#288）。そこで、monaco-yaml に渡す monaco の createWebWorker だけを、
// 古い形を新しい形に直す関数に替える。直し方は、monaco-editor が自分の言語の worker に使う
// esm/vs/internal/common/workers.js の createWebWorker と同じ（worker を作り、"ignore" と createData を送る）。

/** monaco-editor 0.52 までの createWebWorker の引数（monaco-worker-manager が渡すもの）。 */
export interface LegacyWebWorkerOptions {
  label?: string;
  moduleId?: string;
  createData?: unknown;
  host?: Record<string, (...args: never[]) => unknown>;
  keepIdleModels?: boolean;
}

/** monaco-editor 0.53 からの createWebWorker の引数。 */
export interface WorkerWebWorkerOptions<H> {
  worker: Worker | Promise<Worker>;
  host?: H;
  keepIdleModels?: boolean;
}

/** worker を、その名前（label。例: yaml）から作る関数。 */
export type CreateWorkerByLabel = (label: string) => Worker;

const defaultLabel = "monaco-editor-worker";

/**
 * 新しい形の createWebWorker を、古い形の引数でも呼べるようにした関数を返す。worker を持つ引数は、
 * そのまま渡す。古い形の引数なら、createWorker で label の worker を作る。そして worker の初めのメッセージ
 * （"ignore"）と、worker の側の create に渡す createData を送ってから、新しい形で呼ぶ。
 */
export function acceptLegacyWebWorkerOptions<H, W>(
  createWebWorker: (opts: WorkerWebWorkerOptions<H>) => W,
  createWorker: CreateWorkerByLabel,
): (opts: LegacyWebWorkerOptions | WorkerWebWorkerOptions<H>) => W {
  return (opts) => {
    if ("worker" in opts) {
      return createWebWorker(opts);
    }
    const worker = createWorker(opts.label ?? defaultLabel);
    worker.postMessage("ignore");
    worker.postMessage(opts.createData);
    return createWebWorker({ worker, host: opts.host as H | undefined, keepIdleModels: opts.keepIdleModels });
  };
}
