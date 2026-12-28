import { createServer, type Server } from "node:http";
import type { AddressInfo } from "node:net";
import { request, type APIRequestContext } from "@playwright/test";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { cleanUpFailure } from "./api";
import { rpc } from "./rpc";

/** 本物の HTTP のサーバー。StopRecording には答えず、DeleteSnapshot は答えずに切り、DeleteCapture には not_found を返す。 */
let server: Server;
let api: APIRequestContext;

beforeEach(async () => {
  server = createServer((req, res) => {
    if (req.url?.endsWith("/DeleteSnapshot")) {
      req.socket.destroy();
    } else if (req.url?.endsWith("/DeleteCapture")) {
      res.writeHead(404, { "content-type": "application/json" }).end(JSON.stringify({ code: "not_found" }));
    }
  });
  await new Promise<void>((resolve) => server.listen(0, "127.0.0.1", resolve));
  api = await request.newContext({ baseURL: `http://127.0.0.1:${(server.address() as AddressInfo).port}` });
});
afterEach(async () => {
  await api.dispose();
  server.closeAllConnections();
  server.close();
});

describe("cleanUpFailure", () => {
  it("tells what was left when the connection is cut, instead of throwing", async () => {
    const sent = rpc("SnapshotService", "DeleteSnapshot", { id: "s1" });
    const failure = await cleanUpFailure(api, sent, ["not_found"]);
    expect(failure).toContain('後始末に失敗しました。SnapshotService/DeleteSnapshot {"id":"s1"}');
    expect(failure).toContain("ECONNRESET");
  });

  it("tells when no answer comes in time", async () => {
    const failure = await cleanUpFailure(api, rpc("TraceService", "StopRecording"), ["not_found"], 50);
    expect(failure).toContain("後始末に失敗しました。TraceService/StopRecording");
    expect(failure).toContain("50ms");
  });

  it("accepts what is already gone", async () => {
    const sent = rpc("CaptureService", "DeleteCapture", { id: "c1" });
    expect(await cleanUpFailure(api, sent, ["not_found"])).toBeUndefined();
  });
});
