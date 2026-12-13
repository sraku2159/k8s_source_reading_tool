// monaco-editor の worker の手順を話すクラス（esm/vs/base/common/worker/webWorker.js）。型の定義が配られていないので、
// テスト（yamlWorker.contract.test.ts）で使う分だけを書く。
declare module "monaco-editor/base/common/worker/webWorker" {
  export class WebWorkerClient {
    constructor(worker: {
      getId(): number;
      postMessage(msg: unknown): void;
      onMessage(listener: (msg: unknown) => void): { dispose(): void };
      onError(listener: (err: unknown) => void): { dispose(): void };
      dispose(): void;
    });
    readonly proxy: unknown;
  }
}
