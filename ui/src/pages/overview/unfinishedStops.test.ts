import { describe, expect, it } from "vitest";
import { unfinishedStops } from "./unfinishedStops";

describe("unfinishedStops", () => {
  it("separates the components that cannot stop from the ones that still run", () => {
    const states = [
      { component: "etcd", process: "running", reason: "" },
      { component: "kube-apiserver", process: "shutting-down", reason: "" },
      { component: "kube-controller-manager", process: "stopped", reason: "" },
      { component: "kube-proxy", process: "failed", reason: "exited" },
      { component: "kube-scheduler", process: "shutting-down", reason: "process 7 is traced" },
      { component: "kubelet", process: "", reason: "" },
    ];
    expect(unfinishedStops(states)).toEqual({
      stuck: [{ name: "kube-scheduler", reason: "process 7 is traced" }],
      running: ["etcd", "kube-apiserver"],
    });
  });
});
