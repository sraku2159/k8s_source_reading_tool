import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { describe, expect, it } from "vitest";
import { HeaderSchema, ResultSchema, StepSchema, UnplacedProbeSchema } from "../../gen/trace/v1/trace_pb";
import { formatClock } from "../../api/timestamp";
import { unplacedGroups, unplacedItem } from "./unplacedProbes";

describe("unplacedGroups", () => {
  it("置けなかった定義がなければ空にする", () => {
    const none = { unobserved: [], observedLater: [] };
    expect(unplacedGroups(undefined, undefined, [])).toEqual(none);
    expect(
      unplacedGroups(create(HeaderSchema, { unplaced: { "kube-scheduler": { probes: [] } } }), undefined, []),
    ).toEqual(none);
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
    expect(unplacedGroups(header, undefined, []).unobserved).toEqual([
      {
        component: "kube-controller-manager",
        fixable: false,
        items: [
          {
            id: "kcm-workqueue-push",
            where:
              "k8s.io/client-go/util/workqueue.(*Typed[...]).Add の staging/src/k8s.io/client-go/util/workqueue/queue.go の行",
            reason: "観測する行のコードが関数の中に複数あり（249 行目、260 行目）、どれか決められません。",
            detail: "",
          },
          {
            id: "kcm-sync",
            where: "pkg.sync の入口",
            reason: "今のビルドのソースに、この関数がありません。消えたか、名前が変わったか、書き直されています。",
            detail: "",
          },
        ],
      },
      {
        component: "kube-scheduler",
        fixable: false,
        items: [
          {
            id: "scheduler-assume",
            where: "k8s.io/kubernetes/pkg/scheduler.(*Scheduler).assume の pkg/scheduler/schedule_one.go の行",
            reason:
              "条件か取り出す値の式が読む assumedPodInfo が、この位置にありません。引数やローカル変数の名前が変わったか、なくなっています。",
            detail: "",
          },
        ],
      },
    ]);
  });

  it("時刻を残す前のトレースでも、途中で直した定義と、途中から外した定義には、そのことを書く", () => {
    const entry = (id: string, detail: string) => ({ id, function: "f", point: "entry", reason: "rejected", detail });
    const header = create(HeaderSchema, {
      unplaced: {
        etcd: { probes: [entry("fixed", "first")] },
        "kube-apiserver": { probes: [entry("kept", "first"), entry("removed", "first")] },
        "kube-proxy-0": { probes: [entry("same", "first")] },
      },
    });
    const result = create(ResultSchema, {
      unplaced: {
        etcd: { probes: [] },
        "kube-apiserver": { probes: [entry("kept", "second"), entry("new", "third")] },
      },
    });
    const rejected = "トレーサーがこの定義を観測できないので外しました。";
    const ended = "記録の途中で定義を変えたので、そのあとは外していません。";
    const started = "記録を始めたあとに外しました。その前にこの ID で観測した処理は、トレースに残っています。";
    const steps = [create(StepSchema, { component: "kube-apiserver", probe: "new" })];
    const groups = unplacedGroups(header, result, steps).unobserved;
    expect(groups.map((g) => [g.component, g.fixable, g.items.map((i) => [i.id, i.reason])])).toEqual([
      ["etcd", false, [["fixed", rejected + ended]]],
      [
        "kube-apiserver",
        true,
        [
          ["removed", rejected + ended],
          ["kept", rejected],
          ["new", rejected + started],
        ],
      ],
      ["kube-proxy-0", true, [["same", rejected]]],
    ]);
  });

  it("知らない理由は、ソースを読めなかったこととして出す", () => {
    const header = create(HeaderSchema, {
      unplaced: { etcd: { probes: [{ id: "x", function: "f", point: "return", reason: "something-new" }] } },
    });
    expect(unplacedGroups(header, undefined, []).unobserved[0]?.items[0]).toEqual({
      id: "x",
      where: "f の戻り",
      reason: "ソースを読めなかったので、確かめられませんでした。",
      detail: "",
    });
  });

  it("途中から観測した定義を、観測を始めた時刻と一緒に分けて出す", () => {
    const at = (iso: string) => timestampFromDate(new Date(iso));
    const [first, second] = [at("2026-12-23T01:00:10Z"), at("2026-12-23T01:00:20Z")];
    const entry = (id: string, extra: object = {}) => ({
      id,
      function: "f",
      point: "entry",
      reason: "rejected",
      detail: "raw",
      cause: "function-missing",
      ...extra,
    });
    const header = create(HeaderSchema, { unplaced: { etcd: { probes: [entry("start"), entry("removed")] } } });
    const result = create(ResultSchema, {
      unplaced: {
        etcd: {
          probes: [
            entry("start", { until: second }),
            entry("removed", { until: second, removed: true }),
            entry("later", { since: first }),
            entry("mid", { since: first, until: second }),
          ],
        },
      },
    });
    const step = (probe: string, time: string, component = "etcd") =>
      create(StepSchema, { component, probe, time: at(time) });
    // later は外す前に観測していて、mid は足した時点で誤っていたので、外す前の観測がない。
    const steps = [
      step("later", "2026-12-23T01:00:09.999Z"),
      step("mid", "2026-12-23T01:00:21Z"),
      step("mid", "2026-12-23T01:00:05Z", "kube-apiserver"),
    ];
    const groups = unplacedGroups(header, result, steps);
    const reasons = (g: typeof groups.unobserved) =>
      g[0]?.items.map((i) => [i.id, i.reason.split("ない関数です。")[1]]);
    const since = `${formatClock(first)} に外しました。その前にこの ID で観測した処理は、`;
    expect(reasons(groups.observedLater)).toEqual([
      ["start", `${formatClock(second)} に観測を始めました。`],
      ["mid", `${since}トレースにありません。${formatClock(second)} に観測を始めました。`],
    ]);
    expect(reasons(groups.unobserved)).toEqual([
      ["removed", `${formatClock(second)} に定義を外したか、使わない状態になりました。そのあとも観測していません。`],
      ["later", `${since}トレースに残っています。`],
    ]);
    expect(groups.unobserved[0]?.fixable).toBe(true);
    expect(groups.observedLater[0]?.items[0]?.detail).toBe("raw");
  });

  it("トレーサーが外した原因を文にする", () => {
    const sentence = (extra: object) =>
      unplacedItem(create(UnplacedProbeSchema, { id: "x", function: "f", reason: "rejected", ...extra })).reason;
    expect(sentence({ cause: "file-missing", file: "pkg/a.go" })).toContain("pkg/a.go のコードがありません");
    expect(sentence({ cause: "line-missing" })).toContain("この行で実行するコードがありません");
    expect(sentence({ cause: "variable-missing", variables: ["kye"] })).toContain("kye が、この位置で見えません");
    expect(sentence({ cause: "bad-expression" })).toContain("式を、この位置で評価できません");
    expect(sentence({ cause: "too-many-probes" })).toContain("多すぎます");
    expect(sentence({ cause: "something-new" })).toBe("トレーサーがこの定義を観測できないので外しました。");
  });
});
