import { create } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import { GoalSchema, NoteLinkSchema, NoteSchema } from "../../gen/ui/v1/ui_pb";
import { filterNotes, goalLink, linkView, noFilter, noteRefs, notesAt, subgoalLink } from "./notes";

const code = (ref: string, commit = "0123456789abcdef") =>
  create(NoteLinkSchema, {
    target: {
      case: "code",
      value: {
        source: "kubernetes",
        commit,
        ref,
        file: "pkg/controller/replicaset/replica_set.go",
        line: 677,
        function: "k8s.io/kubernetes/pkg/controller/replicaset.(*ReplicaSetController).manageReplicas",
      },
    },
  });
const step = create(NoteLinkSchema, { target: { case: "step", value: { traceId: "t1", stepId: "s1" } } });
const goals = [
  create(GoalSchema, { id: "g1", title: "だれが増やすか", subgoals: [{ id: "sg", title: "etcd に書く" }] }),
];
const note = (id: string, body: string, ...links: ReturnType<typeof goalLink>[]) =>
  create(NoteSchema, { id, body, links });

describe("linkView", () => {
  it.each([
    ["ゴール", goalLink("g1"), { text: "ゴール「だれが増やすか」", to: "/goals/g1" }],
    [
      "サブゴール",
      subgoalLink("g1", "sg"),
      { text: "サブゴール「etcd に書く」（ゴール「だれが増やすか」）", to: "/goals/g1" },
    ],
    [
      "消したサブゴール",
      subgoalLink("g1", "gone"),
      { text: "ゴール「だれが増やすか」の、消したサブゴール", to: "/goals/g1" },
    ],
    ["消えたゴール", goalLink("g9"), { text: "見つからないゴール g9" }],
    ["ステップ", step, { text: "トレース t1 のステップ s1", to: "/traces/t1/read/s1" }],
    [
      "コード",
      code("v1.38.0"),
      {
        text: "kubernetes v1.38.0 の pkg/controller/replicaset/replica_set.go:677 replicaset.(*ReplicaSetController).manageReplicas",
      },
    ],
    ["知らない先", create(NoteLinkSchema), { text: "このツールが知らない先" }],
  ])("names %s", (_, link, want) => {
    expect(linkView(link, goals)).toEqual(want);
  });

  it("does not call a goal missing before the goals are read, and names a commit without a ref", () => {
    expect(linkView(goalLink("g1"), undefined)).toEqual({ text: "ゴール g1" });
    expect(linkView(code(""), goals).text).toContain("kubernetes 0123456789ab の ");
  });
});

describe("filterNotes", () => {
  const notes = [
    note("a", "Pod を数える", code("v1.38.0"), goalLink("g1")),
    note("b", "ETCD に残す", subgoalLink("g1", "sg")),
    note("c", "どこにも付けない"),
    note("d", "前のバージョン", code("v1.37.0")),
  ];
  const ids = (change: Partial<typeof noFilter>) =>
    filterNotes(notes, { ...noFilter, ...change }, goals).map((n) => n.id);

  it("finds every word in the body or in the places, ignoring the case", () => {
    expect(ids({})).toEqual(["a", "b", "c", "d"]);
    expect(ids({ query: "etcd 書く" })).toEqual(["b"]);
    expect(ids({ query: "managereplicas だれが" })).toEqual(["a"]);
    expect(ids({ query: "ない言葉" })).toEqual([]);
  });

  it("narrows by the kind of the place and by the version", () => {
    expect(ids({ kind: "code" })).toEqual(["a", "d"]);
    expect(ids({ kind: "goal" })).toEqual(["a"]);
    expect(ids({ kind: "none" })).toEqual(["c"]);
    expect(ids({ ref: "v1.37.0" })).toEqual(["d"]);
    expect(noteRefs(notes)).toEqual(["v1.37.0", "v1.38.0"]);
  });

  it("finds the notes of one place only", () => {
    expect(notesAt(notes, goalLink("g1")).map((n) => n.id)).toEqual(["a"]);
    expect(notesAt(notes, subgoalLink("g1", "other"))).toEqual([]);
  });
});
