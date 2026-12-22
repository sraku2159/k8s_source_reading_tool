import { describe, expect, it } from "vitest";
import { causeLines } from "./causeLines";

const log = (...texts: string[]) => texts.map((text) => ({ text }));
const usage = Array.from({ length: 200 }, (_, i) => `      --flag-${i} string   Error: this is a description`);
const limits = { tail: 8, max: 3 };

describe("causeLines", () => {
  // どれも、本物のバイナリの出力（kube-scheduler v1.20.15・v1.36.8、etcd v3.4.13）。
  it.each([
    ["cobra", "Error: unknown flag: --nope"],
    ["Go flag", "flag provided but not defined: -nope"],
    ["klog before exit", 'E1222 13:29:48.670742   25867 run.go:72] "command failed" err="stat /nope: no such file"'],
    ["capnslog", "2026-12-22 13:29:49.297865 C | etcdmain: cannot access data directory: mkdir /proc/x"],
    ["zap", '{"level":"fatal","ts":"2026-12-22T13:29:49.297Z","msg":"discovery failed"}'],
    ["panic", "panic: runtime error: index out of range [1] with length 1"],
    ["klog fatal", "F1222 13:29:48.670742   25867 server.go:158] leaderelection lost"],
  ])("finds the error of %s before a long usage", (_, line) => {
    expect(causeLines(log("$ /bin/x --nope", line, ...usage), limits)).toEqual([{ text: line }]);
  });

  it("leaves out the lines shown at the end, earlier runs, and errors that did not end the process", () => {
    const lines = log(
      "$ /bin/x",
      "panic: of the earlier run",
      "exited: exit status 2",
      "$ /bin/x",
      "E1222 13:29:48.670742   25867 reflector.go:1] connection refused",
      ...usage,
      "Error: at the end",
    );
    expect(causeLines(lines, limits)).toEqual([]);
  });

  it("keeps the newest lines", () => {
    const lines = log("Error: 1", "Error: 2", "Error: 3", "Error: 4", ...usage);
    expect(causeLines(lines, limits)).toEqual(log("Error: 2", "Error: 3", "Error: 4"));
  });
});
