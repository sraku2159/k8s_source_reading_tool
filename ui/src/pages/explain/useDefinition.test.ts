import { Code, ConnectError } from "@connectrpc/connect";
import { cleanup, renderHook, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { useDefinition, type DefinitionAnswer } from "./useDefinition";

afterEach(cleanup);

const lookup = (key: string | undefined, find: () => Promise<DefinitionAnswer>) =>
  renderHook(() => useDefinition(key, "kube-apiserver", find)).result;

describe("useDefinition", () => {
  it("does not look up without a key", () => {
    const result = lookup(undefined, () => Promise.reject(new Error("must not be called")));
    expect(result.current).toEqual({ state: "unavailable" });
  });

  it("tells to build the component when the answer is not_found", async () => {
    const result = lookup("profiling", () => Promise.reject(new ConnectError("not built", Code.NotFound)));
    expect(result.current).toEqual({ state: "loading" });
    await waitFor(() => expect(result.current).toEqual({ state: "notBuilt", component: "kube-apiserver" }));
  });

  it("shows why the lookup failed for other errors", async () => {
    const result = lookup("profiling", () => Promise.reject(new ConnectError("boom", Code.Internal)));
    await waitFor(() => expect(result.current.state).toBe("failed"));
    expect(result.current).toMatchObject({
      failure: { text: expect.stringContaining("定義の場所の取得"), detail: "[internal] boom" },
    });
  });
});
