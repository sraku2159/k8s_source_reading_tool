import { describe, expect, it, vi } from "vitest";
import { acceptLegacyWebWorkerOptions, type WorkerWebWorkerOptions } from "./legacyWorker";

/** postMessage で送ったものを覚える、フェイクの worker。 */
function fakeWorker(label: string) {
  const sent: unknown[] = [];
  return { label, sent, postMessage: (m: unknown) => sent.push(m) } as unknown as Worker & {
    label: string;
    sent: unknown[];
  };
}

describe("acceptLegacyWebWorkerOptions", () => {
  it("creates the worker of the label, sends the first message and the create data, and passes the worker on", () => {
    const created: ReturnType<typeof fakeWorker>[] = [];
    const createWorker = vi.fn((label: string) => {
      const w = fakeWorker(label);
      created.push(w);
      return w;
    });
    const calls: WorkerWebWorkerOptions<unknown>[] = [];
    const create = acceptLegacyWebWorkerOptions((opts: WorkerWebWorkerOptions<unknown>) => {
      calls.push(opts);
      return "proxy";
    }, createWorker);

    const createData = { enableSchemaRequest: false, schemas: [] };
    expect(create({ label: "yaml", moduleId: "vs/language/yaml/yamlWorker", createData })).toBe("proxy");

    expect(createWorker).toHaveBeenCalledWith("yaml");
    expect(created[0]?.sent).toEqual(["ignore", createData]);
    expect(calls).toEqual([{ worker: created[0], host: undefined, keepIdleModels: undefined }]);
  });

  it("uses the default label when none is given, and keeps the host and keepIdleModels", () => {
    const createWorker = vi.fn(fakeWorker);
    const calls: WorkerWebWorkerOptions<unknown>[] = [];
    const host = { ping: () => "pong" };
    acceptLegacyWebWorkerOptions(
      (opts: WorkerWebWorkerOptions<unknown>) => calls.push(opts),
      createWorker,
    )({
      host,
      keepIdleModels: true,
    });
    expect(createWorker).toHaveBeenCalledWith("monaco-editor-worker");
    expect(calls[0]?.host).toBe(host);
    expect(calls[0]?.keepIdleModels).toBe(true);
  });

  it("passes options that already have a worker through unchanged", () => {
    const createWorker = vi.fn(fakeWorker);
    const worker = fakeWorker("given");
    const calls: WorkerWebWorkerOptions<unknown>[] = [];
    const opts = { worker, keepIdleModels: true };
    acceptLegacyWebWorkerOptions((o: WorkerWebWorkerOptions<unknown>) => calls.push(o), createWorker)(opts);
    expect(createWorker).not.toHaveBeenCalled();
    expect(calls).toEqual([opts]);
    expect(worker.sent).toEqual([]);
  });
});
