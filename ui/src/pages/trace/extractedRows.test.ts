import { describe, expect, it } from "vitest";
import { extractedRows } from "./extractedRows";

const proxyWrite = (ip: Record<string, string>) => ({ servicePort: "default/web:http", port: "80", ...ip });

describe("extractedRows", () => {
  it("says the attempts of the scheduler are the number of tries of the Pod", () => {
    expect(extractedRows({ uid: "u-1", attempts: "2" })).toEqual([
      {
        name: "attempts",
        label: "スケジューリングの試行回数",
        value: "2",
        note: "この Pod のスケジューリングは 2 回目です。回数には、このステップの試行も入ります。",
      },
      { name: "uid", label: "UID", value: "u-1", note: undefined },
    ]);
  });

  it("lists unknown values by name after the known ones, and keeps unreadable values without a note", () => {
    expect(extractedRows({ zeta: "1", alpha: "x", attempts: "" })).toEqual([
      { name: "attempts", label: "スケジューリングの試行回数", value: undefined, note: undefined },
      { name: "alpha", label: undefined, value: "x", note: undefined },
      { name: "zeta", label: undefined, value: "1", note: undefined },
    ]);
  });

  it("notes a creation, and a request kube-apiserver made to itself", () => {
    const notes = (x: Record<string, string>) => extractedRows(x).map((r) => r.note);
    const readAt = "この書き込みの前に、同じ goroutine が呼んだ admission.NewAttributesRecord の引数から読みました。";
    expect(notes({ requester: "system:apiserver", expectedRevision: "0" })).toEqual([
      `kube-apiserver が、別の要求の途中などで、自分に要求しました。${readAt}`,
      "キーがまだないことを確かめてから書きます（作成）。",
    ]);
    expect(notes({ requester: "system:admin", expectedRevision: "41" })).toEqual([readAt, undefined]);
  });

  it.each([
    [
      "4 bytes",
      { clusterIPLen: "4", clusterIP0: "10", clusterIP1: "96", clusterIP2: "0", clusterIP3: "7", clusterIP10: "" },
    ],
    [
      "IPv4 mapped to IPv6",
      {
        clusterIPLen: "16",
        clusterIP0: "0",
        clusterIP10: "255",
        clusterIP11: "255",
        clusterIP12: "10",
        clusterIP13: "96",
        clusterIP14: "0",
        clusterIP15: "7",
      },
    ],
  ])("joins the bytes of the cluster IP: %s", (_, bytes) => {
    expect(extractedRows(proxyWrite(bytes)).map((r) => [r.name, r.value])).toEqual([
      ["servicePort", "default/web:http"],
      ["clusterIP", "10.96.0.7"],
      ["port", "80"],
    ]);
  });

  it.each([
    ["IPv6", { clusterIPLen: "16", clusterIP10: "0", clusterIP11: "0" }],
    ["an unreadable byte", { clusterIPLen: "4", clusterIP0: "10", clusterIP1: "", clusterIP2: "0", clusterIP3: "7" }],
  ])("keeps the bytes that do not make an IPv4 address: %s", (_, bytes) => {
    const names = extractedRows(proxyWrite(bytes)).map((r) => r.name);
    expect(names).toEqual(["servicePort", "port", ...Object.keys(bytes).toSorted()]);
  });
});
