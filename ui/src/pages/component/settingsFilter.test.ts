import { create } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import { FeatureGateSettingSchema, FlagSettingSchema } from "../../gen/ui/v1/ui_pb";
import { noEdits, type Edits } from "./settings";
import {
  emptyReason,
  filterFlags,
  filterGates,
  flagChanged,
  gateChanged,
  initialFilter,
  type SettingsFilter,
} from "./settingsFilter";

const flags = [
  create(FlagSettingSchema, { name: "v", default: "0", value: "2", description: "number for the log level verbosity" }),
  create(FlagSettingSchema, { name: "address", default: "0.0.0.0", description: "The IP address on which to listen." }),
  create(FlagSettingSchema, { name: "port", default: "6443", value: "6443", description: "The port to serve on." }),
  create(FlagSettingSchema, { name: "profiling", default: "true", loaded: "false", description: "Enable profiling." }),
];

const gates = [
  create(FeatureGateSettingSchema, { name: "AllAlpha", default: false }),
  create(FeatureGateSettingSchema, {
    name: "CBORServingAndStorage",
    default: false,
    enabled: true,
    kep: { number: 4222n, title: "CBOR Serializer" },
  }),
  create(FeatureGateSettingSchema, { name: "LegacyThing", default: true, enabled: true }),
  create(FeatureGateSettingSchema, { name: "Watched", default: false, loaded: true }),
];

const names = (items: readonly { name: string }[]) => items.map((i) => i.name);

describe("flagChanged", () => {
  it.each([
    { name: "v", edits: noEdits, want: true },
    { name: "address", edits: noEdits, want: false },
    // デフォルト値と同じ値でも、指定していれば起動オプションとして渡し続けるので出す。
    { name: "port", edits: noEdits, want: true },
    // 起動時に読んだ値が指定と違う（まだ反映されていない）。
    { name: "profiling", edits: noEdits, want: true },
    // 画面で変えているものは、デフォルト値と同じにしても出す（入力の途中で行が消えないように）。
    { name: "address", edits: { flags: { address: "0.0.0.0" }, featureGates: {} }, want: true },
  ])("$name with $edits is $want", ({ name, edits, want }) => {
    const flag = flags.find((f) => f.name === name);
    expect(flag && flagChanged(flag, edits)).toBe(want);
  });
});

describe("gateChanged", () => {
  it.each([
    { name: "AllAlpha", edits: noEdits, want: false },
    { name: "CBORServingAndStorage", edits: noEdits, want: true },
    { name: "LegacyThing", edits: noEdits, want: false },
    { name: "Watched", edits: noEdits, want: true },
    { name: "AllAlpha", edits: { flags: {}, featureGates: { AllAlpha: false } }, want: true },
  ])("$name with $edits is $want", ({ name, edits, want }) => {
    const gate = gates.find((g) => g.name === name);
    expect(gate && gateChanged(gate, edits)).toBe(want);
  });
});

describe("filterFlags", () => {
  const cases: { title: string; filter: SettingsFilter; edits?: Edits; want: string[] }[] = [
    { title: "shows only the changed ones at first", filter: initialFilter, want: ["v", "port", "profiling"] },
    {
      title: "shows every flag when not limited to the changed ones",
      filter: { query: "", changedOnly: false },
      want: ["v", "address", "port", "profiling"],
    },
    {
      title: "matches the name with or without the dashes",
      filter: { query: "--ADD", changedOnly: false },
      want: ["address"],
    },
    { title: "matches the description", filter: { query: "serve", changedOnly: false }, want: ["port"] },
    { title: "applies both conditions", filter: { query: "o", changedOnly: true }, want: ["v", "port", "profiling"] },
    {
      title: "keeps the edited ones",
      filter: initialFilter,
      edits: { flags: { address: "" }, featureGates: {} },
      want: ["v", "address", "port", "profiling"],
    },
  ];
  it.each(cases)("$title", ({ filter, edits = noEdits, want }) => {
    const got = filterFlags(flags, edits, filter);
    expect(names(got.shown)).toEqual(want);
    expect(got.total).toBe(flags.length);
  });
});

describe("filterGates", () => {
  it("matches the name and the KEP title", () => {
    expect(names(filterGates(gates, noEdits, { query: "serializer", changedOnly: false }).shown)).toEqual([
      "CBORServingAndStorage",
    ]);
    expect(names(filterGates(gates, noEdits, { query: "legacy", changedOnly: false }).shown)).toEqual(["LegacyThing"]);
    expect(names(filterGates(gates, noEdits, initialFilter).shown)).toEqual(["CBORServingAndStorage", "Watched"]);
  });
});

describe("emptyReason", () => {
  const none = { shown: [], total: 3 };
  it.each([
    { filtered: { shown: [1], total: 3 }, filter: initialFilter, want: undefined },
    { filtered: { shown: [], total: 0 }, filter: initialFilter, want: undefined },
    { filtered: none, filter: initialFilter, want: "none-changed" },
    { filtered: none, filter: { query: " ", changedOnly: true }, want: "none-changed" },
    { filtered: none, filter: { query: "x", changedOnly: true }, want: "no-match-changed" },
    { filtered: none, filter: { query: "x", changedOnly: false }, want: "no-match" },
  ])("$filter with $filtered is $want", ({ filtered, filter, want }) => {
    expect(emptyReason(filtered, filter)).toBe(want);
  });
});
