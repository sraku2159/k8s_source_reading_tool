import { create } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import { FrameValuesSchema, Space, ValueDoubt, ValueSchema } from "../../gen/common/v1/common_pb";
import {
  childEntries,
  fieldsNotKeptReason,
  frameVariableGroups,
  isNotReadText,
  maxSummaryLength,
  notReadReason,
  shortTypeName,
  spaceBadges,
  summarizeValue,
  truncate,
  variablePlace,
  rowReasons,
  variableRow,
} from "./variables";

const value = (init: Parameters<typeof create<typeof ValueSchema>>[1]) => create(ValueSchema, init);

describe("shortTypeName", () => {
  it.each([
    ["*k8s.io/api/core/v1.Pod", "*v1.Pod"],
    ["k8s.io/api/core/v1.Pod", "v1.Pod"],
    ["k8s.io/kubernetes/vendor/k8s.io/api/apps/v1.Deployment", "v1.Deployment"],
    ["[]*k8s.io/api/core/v1.Pod", "[]*v1.Pod"],
    ["[4]k8s.io/apimachinery/pkg/types.UID", "[4]types.UID"],
    ["map[string]*k8s.io/api/core/v1.Pod", "map[string]*v1.Pod"],
    ["map[k8s.io/apimachinery/pkg/types.UID][]k8s.io/api/core/v1.Pod", "map[types.UID][]v1.Pod"],
    [
      "*k8s.io/client-go/util/workqueue.Typed[k8s.io/apimachinery/pkg/types.NamespacedName]",
      "*workqueue.Typed[types.NamespacedName]",
    ],
    ["sigs.k8s.io/structured-merge-diff/v4/fieldpath.Set[string,int]", "fieldpath.Set[string,int]"],
    [
      "func(context.Context, *k8s.io/api/core/v1.Pod) (k8s.io/apimachinery/pkg/runtime.Object, error)",
      "func(context.Context, *v1.Pod) (runtime.Object, error)",
    ],
    ["chan k8s.io/apimachinery/pkg/watch.Event", "chan watch.Event"],
    ["<-chan struct {}", "<-chan struct {}"],
    ["chan<- *k8s.io/client-go/tools/cache.Delta", "chan<- *cache.Delta"],
    ["interface {}(*k8s.io/api/apps/v1.Deployment)", "interface {}(*v1.Deployment)"],
    ["context.Context", "context.Context"],
    ["main.T", "main.T"],
    ["string", "string"],
    ["", ""],
  ])("shortens %s to %s", (type, want) => {
    expect(shortTypeName(type)).toBe(want);
  });
});

describe("summarizeValue", () => {
  it.each([
    ["an int", value({ type: "int", text: "3" }), "3"],
    ["a bool", value({ type: "bool", text: "true" }), "true"],
    ["a float", value({ type: "float64", text: "0.5" }), "0.5"],
    ["a string, quoted", value({ type: "string", text: '"default/web"' }), '"default/web"'],
    ["a nil pointer", value({ type: "*v1.Pod", text: "nil" }), "nil"],
    ["a nil slice (eBPF)", value({ type: "[]string", text: "[]string len: 0, cap: 0, nil" }), "nil"],
    ["a nil map (Delve)", value({ type: "map[string]string", text: "map[string]string nil" }), "nil"],
    ["a nil interface", value({ type: "error", text: "nil" }), "nil"],
    [
      "a slice, by its length",
      value({ type: "[]string", text: '[]string len: 3, cap: 4, ["a","b","c"]', children: [{}, {}, {}] }),
      "len=3",
    ],
    [
      "a slice whose elements were not all read, by its whole length",
      value({ type: "[]int", text: "[]int len: 20, cap: 20, [1,2,...+18 more]", children: [{}, {}] }),
      "len=20",
    ],
    ["an array, by the length in its type", value({ type: "[4]uint8", text: "[1,2,3,4]" }), "len=4"],
    [
      "a map, by its pairs of key and element",
      value({
        type: "map[string]string",
        text: 'map[string]string ["app": "web", "tier": "front", ]',
        children: [{}, {}, {}, {}],
      }),
      "len=2",
    ],
    [
      "a map whose pairs were not all read",
      value({ type: "map[string]int", text: 'map[string]int ["a": 1, ...+9 more]', children: [{}, {}] }),
      "len=10",
    ],
    [
      "a struct, by its first field names and the number of the rest",
      value({
        type: "v1.Pod",
        text: "v1.Pod {…}",
        children: [{ name: "TypeMeta" }, { name: "ObjectMeta" }, { name: "Spec" }, { name: "Status" }],
      }),
      "{TypeMeta, ObjectMeta, Spec, +1}",
    ],
    [
      "a small struct, with all field names",
      value({ type: "types.NamespacedName", children: [{ name: "Namespace" }, { name: "Name" }] }),
      "{Namespace, Name}",
    ],
    ["a struct whose fields were not read", value({ type: "v1.Pod", text: "k8s.io/api/core/v1.Pod {...}" }), "{…}"],
    [
      "a pointer, by what it points to",
      value({ type: "*v1.Pod", children: [{ type: "v1.Pod", children: [{ name: "TypeMeta" }] }] }),
      "→ {TypeMeta}",
    ],
    ["a pointer to an int", value({ type: "*int", text: "*3", children: [{ type: "int", text: "3" }] }), "→ 3"],
    ["a pointer whose target was not read, by its address", value({ type: "*string", text: "0xc100" }), "→ 0xc100"],
    [
      "a pointer written in Delve's address form",
      value({ type: "*v1.Pod", text: "(*k8s.io/api/core/v1.Pod)(0xc000123400)" }),
      "→ 0xc000123400",
    ],
    ["a pointer without an address", value({ type: "*v1.Pod", ref: "r1" }), "→ …"],
    ["a pointer to a value without text", value({ type: "*v1.Pod", children: [{ type: "v1.Pod" }] }), "→ …"],
    [
      "a pointer whose children are the fields of the target",
      value({ type: "*apps.Deployment", children: [{ name: "Name" }, { name: "Spec" }] }),
      "→ {Name, Spec}",
    ],
    [
      "an interface, by the value it holds",
      value({
        type: "runtime.Object",
        concreteType: "*v1.Pod",
        children: [{ name: "data", type: "*v1.Pod", children: [{ type: "v1.Pod", children: [{ name: "Spec" }] }] }],
      }),
      "→ {Spec}",
    ],
    [
      "a map that was not opened (eBPF), by its address",
      value({ type: "map[string]int", text: "map[string]int 0xc0001" }),
      "0xc0001",
    ],
    [
      "a func, without its type in front and with short type names",
      value({ type: "func(*k8s.io/api/core/v1.Pod)", text: "func(*k8s.io/api/core/v1.Pod) 0x1234" }),
      "0x1234",
    ],
    ["an unreadable value", value({ type: "error", unreadable: "optimized away" }), "読めません"],
  ])("summarizes %s", (_, v, want) => {
    expect(summarizeValue(v)).toBe(want);
  });

  it("cuts a long string and keeps it quoted", () => {
    const long = `"${"a".repeat(200)}"`;
    const got = summarizeValue(value({ type: "string", text: long }));
    expect(Array.from(got)).toHaveLength(maxSummaryLength + 1);
    expect(got.startsWith('"aaa')).toBe(true);
    expect(got.endsWith('a…"')).toBe(true);
  });
});

describe("truncate", () => {
  it("keeps short text and cuts long text by characters, not code units", () => {
    expect(truncate("short")).toBe("short");
    const long = "あ".repeat(maxSummaryLength + 5);
    expect(truncate(long)).toBe(`${"あ".repeat(maxSummaryLength - 1)}…`);
  });
});

describe("variableRow", () => {
  it("builds a row with a short type, the summary and the full texts for the title", () => {
    const row = variableRow(
      value({
        name: "pod",
        type: "*k8s.io/api/core/v1.Pod",
        text: "*{...}",
        children: [{ type: "v1.Pod", text: "{...}" }],
      }),
      "pod",
      false,
    );
    expect(row).toEqual({
      doubt: "",
      name: "pod",
      type: "*v1.Pod",
      fullType: "*k8s.io/api/core/v1.Pod",
      summary: "→ {…}",
      fullText: "*{...}",
      state: "read",
      reason: "",
      expandable: true,
      loadable: false,
      place: {},
    });
  });

  it("puts the held type of an interface in parentheses, with short names", () => {
    const row = variableRow(
      value({
        name: "obj",
        type: "k8s.io/apimachinery/pkg/runtime.Object",
        concreteType: "*k8s.io/api/apps/v1.Deployment",
      }),
      "obj",
      false,
    );
    expect(row.type).toBe("runtime.Object(*v1.Deployment)");
  });

  it("marks an unreadable value with its reason", () => {
    const row = variableRow(value({ name: "err", type: "error", unreadable: "optimized away" }), "err", true);
    expect([row.state, row.summary, row.reason, row.expandable]).toEqual([
      "unreadable",
      "読めません",
      "optimized away",
      false,
    ]);
  });

  it("marks a value whose content was not read when recording", () => {
    const row = variableRow(value({ name: "s", type: "string", text: "(string len 12, not read)" }), "s", false);
    expect([row.state, row.summary, row.reason]).toEqual(["notRead", "読んでいません", notReadReason]);
  });

  it("marks only the values that end in (not read) and have no children as not read", () => {
    const slice = value({ type: "[]string", text: "[]string len: 2, cap: 2, (not read)" });
    const iface = value({ type: "error", text: "error (not read)" });
    const typed = value({
      type: "error",
      concreteType: "*errors.errorString",
      text: "error(*errors.errorString) (not read)",
    });
    expect([slice, iface, typed].map((v) => variableRow(v, "v", false).state)).toEqual([
      "notRead",
      "notRead",
      "notRead",
    ]);
  });

  // #704: kube-proxy の svcInfo（pkg/proxy/iptables/proxier.go:1444）。読んだポインタと、中身を読まない文字列のフィールドを持つ。
  it("keeps a value whose fields were read as read, even when one of its fields is a string that was not read", () => {
    const nameStringField = { name: "nameString", type: "string", text: "(string len 29, not read)" };
    const fields = [
      {
        name: "BaseServicePortInfo",
        type: "*k8s.io/kubernetes/pkg/proxy.BaseServicePortInfo",
        text: "(*k8s.io/kubernetes/pkg/proxy.BaseServicePortInfo)(0xc0001234)",
      },
      nameStringField,
    ];
    const structText =
      "k8s.io/kubernetes/pkg/proxy/iptables.servicePortInfo {BaseServicePortInfo: (*k8s.io/kubernetes/pkg/proxy.BaseServicePortInfo)(0xc0001234), nameString: (string len 29, not read)}";
    const target = { type: "k8s.io/kubernetes/pkg/proxy/iptables.servicePortInfo", text: structText, children: fields };
    const pointer = {
      type: "*k8s.io/kubernetes/pkg/proxy/iptables.servicePortInfo",
      text: `*${structText}`,
      children: [target],
    };
    const svcInfo = value({
      name: "svcInfo",
      type: "k8s.io/kubernetes/pkg/proxy.ServicePort",
      concreteType: "*k8s.io/kubernetes/pkg/proxy/iptables.servicePortInfo",
      text: `k8s.io/kubernetes/pkg/proxy.ServicePort(*k8s.io/kubernetes/pkg/proxy/iptables.servicePortInfo) *${structText}`,
      children: [pointer],
    });
    const rows = [
      variableRow(svcInfo, "svcInfo", false),
      variableRow(value(pointer), "(*iptables.servicePortInfo)", false),
      variableRow(value(target), "*(*iptables.servicePortInfo)", false),
    ];
    expect(rows.map((r) => [r.state, r.summary])).toEqual([
      ["read", "→ {BaseServicePortInfo, nameString}"],
      ["read", "→ {BaseServicePortInfo, nameString}"],
      ["read", "{BaseServicePortInfo, nameString}"],
    ]);
    const nameString = variableRow(value(nameStringField), "nameString", false);
    expect([nameString.state, nameString.summary]).toEqual(["notRead", "読んでいません"]);
  });

  it("opens unread content by reading it when it can be read later, and marks it as not read otherwise", () => {
    const pointer = value({ name: "item", type: "*string", text: "0xc100", ref: "0xc100" });
    const later = variableRow(pointer, "item", true);
    expect([later.state, later.expandable, later.loadable]).toEqual(["read", true, true]);
    const recorded = variableRow(pointer, "item", false);
    expect([recorded.state, recorded.summary, recorded.reason, recorded.expandable, recorded.loadable]).toEqual([
      "notRead",
      "→ 0xc100",
      notReadReason,
      false,
      false,
    ]);
  });

  it("marks a struct whose fields were not read and that cannot be opened as not read", () => {
    const meta = value({ name: "ObjectMeta", type: "v1.ObjectMeta", text: "{...}" });
    const recorded = variableRow(meta, "ObjectMeta", false);
    expect([recorded.state, recorded.summary, recorded.reason, recorded.expandable]).toEqual([
      "notRead",
      "{…}",
      notReadReason,
      false,
    ]);
    const snapshot = variableRow(meta, "ObjectMeta", true);
    expect([snapshot.state, snapshot.reason]).toEqual(["notRead", fieldsNotKeptReason]);
  });

  it("keeps a struct whose fields can be read later as a value to open", () => {
    const meta = value({ name: "ObjectMeta", type: "v1.ObjectMeta", text: "{...}", ref: "0xc200" });
    const row = variableRow(meta, "ObjectMeta", true);
    expect([row.state, row.summary, row.expandable, row.loadable]).toEqual(["read", "{…}", true, true]);
  });
});

describe("rowReasons", () => {
  const reasons = (init: Parameters<typeof value>[0]) => rowReasons(variableRow(value(init), "err", false));

  it("has nothing to explain for a value that was read", () => {
    expect(reasons({ text: "nil" })).toEqual([]);
  });

  it("explains a value that was not read, and a value that may be from before the assignment", () => {
    expect(reasons({ unreadable: "optimized away" })).toEqual([
      {
        kind: "summary",
        label: "err を読めなかった理由",
        button: "読めません",
        text: "読めませんでした: optimized away",
      },
    ]);
    expect(reasons({ type: "string", text: "(string len 12, not read)" }).map((r) => [r.kind, r.label])).toEqual([
      ["summary", "err の中身を読んでいない理由"],
    ]);
    expect(reasons({ text: "nil", doubt: ValueDoubt.SAME_NAME }).map((r) => [r.kind, r.button])).toEqual([
      ["doubt", "代入前の可能性"],
    ]);
    expect(reasons({ unreadable: "x", doubt: ValueDoubt.NO_SOURCE }).map((r) => r.kind)).toEqual(["summary", "doubt"]);
  });
});

describe("isNotReadText", () => {
  it.each([
    ["a string that was not read", "(string len 29, not read)", 0, true],
    ["a slice that was not read", "[]int len: 3, cap: 4, (not read)", 0, true],
    ["an interface that was not read", "error(*errors.errorString) (not read)", 0, true],
    ["a struct with a field that was not read", "T {s: (string len 3, not read)}", 2, false],
    ["a pointer to a string that was not read", "*(string len 3, not read)", 1, false],
    ["a value that mentions not read in the middle", "T {s: (string len 3, not read), n: 1}", 0, false],
    ["a read string", '"not read)"', 0, false],
  ])("tells whether %s is a value that was not read", (_, text, childCount, want) => {
    const children = Array.from({ length: childCount }, () => value({ type: "int", text: "1" }));
    expect(isNotReadText(value({ text, children }))).toBe(want);
  });
});

describe("frameVariableGroups", () => {
  it("puts the arguments before the locals and leaves out empty groups", () => {
    const frame = create(FrameValuesSchema, { args: [{ name: "key" }], locals: [{ name: "err" }] });
    expect(frameVariableGroups(frame).map((g) => [g.kind, g.label, g.values.length])).toEqual([
      ["args", "引数", 1],
      ["locals", "ローカル変数", 1],
    ]);
    const onlyLocals = create(FrameValuesSchema, { locals: [{ name: "err" }] });
    expect(frameVariableGroups(onlyLocals).map((g) => g.label)).toEqual(["ローカル変数"]);
    expect(frameVariableGroups(create(FrameValuesSchema, {}))).toEqual([]);
  });
});

describe("childEntries", () => {
  const names = (parent: ReturnType<typeof value>, name: string) => childEntries(parent, name).map((c) => c.name);

  it("uses the field names of a struct", () => {
    expect(names(value({ type: "v1.Pod", children: [{ name: "Spec" }, { name: "Status" }] }), "pod")).toEqual([
      "Spec",
      "Status",
    ]);
  });

  it("names the target of a pointer after the pointer", () => {
    expect(names(value({ type: "*v1.Pod", children: [{ type: "v1.Pod" }] }), "pod")).toEqual(["*pod"]);
  });

  it("names the value held by an interface after its type", () => {
    expect(
      names(value({ type: "runtime.Object", concreteType: "*k8s.io/api/core/v1.Pod", children: [{}] }), "obj"),
    ).toEqual(["(*v1.Pod)"]);
  });

  it("numbers the elements of a slice", () => {
    expect(names(value({ type: "[]string", children: [{}, {}] }), "names")).toEqual(["[0]", "[1]"]);
  });

  it("names the elements of a map after their keys", () => {
    const labels = value({
      type: "map[string]string",
      children: [
        { type: "string", text: '"app"' },
        { type: "string", text: '"web"' },
        { type: "string", text: '"tier"' },
        { type: "string", text: '"front"' },
      ],
    });
    const entries = childEntries(labels, "labels");
    expect(entries.map((e) => [e.name, e.value.text])).toEqual([
      ['"app"', '"web"'],
      ['"tier"', '"front"'],
    ]);
  });

  it("shows both the key and the element of a map whose keys have fields", () => {
    const byName = value({
      type: "map[types.NamespacedName]int",
      children: [
        { type: "types.NamespacedName", children: [{ name: "Name" }] },
        { type: "int", text: "1" },
      ],
    });
    expect(names(byName, "m")).toEqual(["[0] キー", "[0]"]);
  });
});

describe("variablePlace", () => {
  it("takes the space, the address in hex and the pointed-to space from the value", () => {
    expect(variablePlace(value({ space: Space.STACK, address: 0xc000123450n, pointsTo: Space.HEAP }))).toEqual({
      space: "stack",
      address: "0xc000123450",
      pointsTo: "heap",
    });
  });

  it("leaves out an unknown space and a zero address, as for a value in a register", () => {
    expect(variablePlace(value({ space: Space.REGISTER, pointsTo: Space.UNSPECIFIED }))).toEqual({ space: "register" });
  });

  it("is empty for an older record that has no space", () => {
    expect(variablePlace(value({ text: "3" }))).toEqual({});
  });

  it.each([
    [Space.DATA, "data"],
    [Space.BSS, "bss"],
    [Space.RODATA, "rodata"],
    [Space.TEXT, "text"],
    [Space.OTHER, "other"],
  ] as const)("maps space %i to %s", (space, expected) => {
    expect(variablePlace(value({ space })).space).toBe(expected);
  });
});

describe("variableRow place", () => {
  it("puts the value's space on the row", () => {
    const row = variableRow(
      value({ name: "n", type: "int", text: "3", space: Space.STACK, address: 0x10n }),
      "n",
      false,
    );
    expect(row.place).toEqual({ space: "stack", address: "0x10" });
  });
});

describe("spaceBadges", () => {
  it("shows nothing when the space is not known", () => {
    expect(spaceBadges({})).toEqual([]);
  });

  it("shows the space with its address, then the space it points to", () => {
    expect(spaceBadges({ space: "stack", address: "0xc000123450", pointsTo: "heap" })).toEqual([
      { kind: "space", label: "スタック", title: "この値がある空間: スタック（番地 0xc000123450）" },
      { kind: "pointsTo", label: "→ ヒープ", title: "指す先の空間: ヒープ" },
    ]);
  });

  it("leaves out the address for a value in a register", () => {
    expect(spaceBadges({ space: "register", pointsTo: "bss" })).toEqual([
      { kind: "space", label: "レジスタ", title: "この値がある空間: レジスタ" },
      { kind: "pointsTo", label: "→ BSS", title: "指す先の空間: BSS" },
    ]);
  });

  it("shows only where a value points when its own space is not known", () => {
    expect(spaceBadges({ pointsTo: "text" })).toEqual([
      { kind: "pointsTo", label: "→ コード", title: "指す先の空間: コード" },
    ]);
  });
});
