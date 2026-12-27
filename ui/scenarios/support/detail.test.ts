import { createServer, type Server } from "node:http";
import type { AddressInfo } from "node:net";
import { request, type APIRequestContext } from "@playwright/test";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { deleteSnapshots, snapshotWhileSubmitting, withDetailedFunction, type CaptureJson } from "./detail";

const kcm = "kube-controller-manager";

/** 本物の HTTP のサーバー。answers にある RPC にはその応答を、ほかには空の応答を返し、受けた呼び出しを calls に残す。 */
let server: Server;
let api: APIRequestContext;
let answers: Record<string, () => unknown>;
let calls: string[];

beforeEach(async () => {
  answers = {};
  calls = [];
  server = createServer((req, res) => {
    let body = "";
    req.on("data", (chunk) => (body += String(chunk)));
    req.on("end", () => {
      const method = req.url?.split("/").pop() ?? "";
      calls.push(`${method} ${body}`);
      res.writeHead(200, { "content-type": "application/json" }).end(JSON.stringify(answers[method]?.() ?? {}));
    });
  });
  await new Promise<void>((resolve) => server.listen(0, "127.0.0.1", resolve));
  api = await request.newContext({ baseURL: `http://127.0.0.1:${(server.address() as AddressInfo).port}` });
});
afterEach(async () => {
  await api.dispose();
  server.close();
});

const changes = () => calls.filter((c) => /^(Set|Remove|Delete)/.test(c));

describe("withDetailedFunction", () => {
  const capture = (id: string, fn: string): CaptureJson => ({ id, component: kcm, function: fn });
  /** スナップショットを取ったあとで失敗するシナリオ。取るのは、fn のものと、ほかの関数のもの。 */
  const failing = async () => {
    answers.ListCaptures = () => ({ captures: [capture("old", "fn"), capture("new", "fn"), capture("other", "gn")] });
    throw new Error("the scenario failed");
  };

  it("deletes only the captures of the function that were added, even when the scenario fails", async () => {
    answers.ListCaptures = () => ({ captures: [capture("old", "fn")] });
    await expect(withDetailedFunction(api, kcm, "fn", failing)).rejects.toThrow("the scenario failed");
    expect(changes()).toEqual([
      `RemoveDetailedFunction {"component":"${kcm}","function":"fn"}`,
      'DeleteCapture {"id":"new"}',
    ]);
  });

  it("puts back a function that was set before", async () => {
    answers.ListDetailedFunctions = () => ({ functions: [{ component: kcm, function: "fn", limit: 7 }] });
    await withDetailedFunction(api, kcm, "fn", () => Promise.resolve());
    expect(changes()).toEqual([`SetDetailedFunction {"function":{"component":"${kcm}","function":"fn","limit":7}}`]);
  });
});

describe("snapshotWhileSubmitting", () => {
  it("leaves the ID to delete when the snapshot was not taken in the recording", async () => {
    answers.TakeSnapshot = () => ({ snapshot: { id: "s9" } });
    const taken: string[] = [];
    await expect(snapshotWhileSubmitting(api, "web", taken)).rejects.toThrow("記録の途中に取れませんでした");
    await deleteSnapshots(api, taken);
    expect(changes()).toEqual(['DeleteSnapshot {"id":"s9"}']);
  });
});
