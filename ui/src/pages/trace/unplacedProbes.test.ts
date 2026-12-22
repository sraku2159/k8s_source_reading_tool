import { create } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import { HeaderSchema } from "../../gen/trace/v1/trace_pb";
import { unplacedGroups } from "./unplacedProbes";

describe("unplacedGroups", () => {
  it("置けなかった定義がなければ空にする", () => {
    expect(unplacedGroups(undefined)).toEqual([]);
    expect(unplacedGroups(create(HeaderSchema, { unplaced: { "kube-scheduler": { probes: [] } } }))).toEqual([]);
  });

  it("コンポーネントの名前の順に、位置と理由の文をつける", () => {
    const header = create(HeaderSchema, {
      unplaced: {
        "kube-scheduler": {
          probes: [
            {
              id: "scheduler-assume",
              function: "k8s.io/kubernetes/pkg/scheduler.(*Scheduler).assume",
              file: "pkg/scheduler/schedule_one.go",
              point: "line",
              reason: "variable-missing",
              variables: ["assumedPodInfo"],
            },
          ],
        },
        "kube-controller-manager": {
          probes: [
            {
              id: "kcm-workqueue-push",
              function: "k8s.io/client-go/util/workqueue.(*Typed[...]).Add",
              file: "staging/src/k8s.io/client-go/util/workqueue/queue.go",
              point: "line",
              reason: "line-ambiguous",
              lines: [249n, 260n],
            },
            { id: "kcm-sync", function: "pkg.sync", point: "entry", reason: "function-missing" },
          ],
        },
      },
    });
    expect(unplacedGroups(header)).toEqual([
      {
        component: "kube-controller-manager",
        items: [
          {
            id: "kcm-workqueue-push",
            where:
              "k8s.io/client-go/util/workqueue.(*Typed[...]).Add の staging/src/k8s.io/client-go/util/workqueue/queue.go の行",
            reason: "観測する行のコードが関数の中に複数あり（249 行目、260 行目）、どれか決められません。",
          },
          {
            id: "kcm-sync",
            where: "pkg.sync の入口",
            reason: "今のビルドのソースに、この関数がありません。消えたか、名前が変わったか、書き直されています。",
          },
        ],
      },
      {
        component: "kube-scheduler",
        items: [
          {
            id: "scheduler-assume",
            where: "k8s.io/kubernetes/pkg/scheduler.(*Scheduler).assume の pkg/scheduler/schedule_one.go の行",
            reason:
              "条件か取り出す値の式が読む assumedPodInfo が、この位置にありません。引数やローカル変数の名前が変わったか、なくなっています。",
          },
        ],
      },
    ]);
  });

  it("知らない理由は、ソースを読めなかったこととして出す", () => {
    const header = create(HeaderSchema, {
      unplaced: { etcd: { probes: [{ id: "x", function: "f", point: "return", reason: "something-new" }] } },
    });
    expect(unplacedGroups(header)[0]?.items[0]).toEqual({
      id: "x",
      where: "f の戻り",
      reason: "ソースを読めなかったので、確かめられませんでした。",
    });
  });
});
