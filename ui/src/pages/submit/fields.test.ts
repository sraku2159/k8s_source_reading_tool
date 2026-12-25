import { describe, expect, it } from "vitest";
import { childSchema, formatInput, initialValue, inputKind, missingFields, parseInput, pathLabel } from "./fields";
import type { JsonSchema, JsonValue } from "./schema";

describe("pathLabel", () => {
  it("joins keys with dots and writes indexes in brackets", () => {
    expect(pathLabel([])).toBe("");
    expect(pathLabel(["spec"])).toBe("spec");
    expect(pathLabel(["spec", "template", "spec", "containers", 0, "image"])).toBe(
      "spec.template.spec.containers[0].image",
    );
  });
});

describe("childSchema", () => {
  const schema: JsonSchema = { type: "object", properties: { a: { type: "string" } }, items: { type: "integer" } };
  it("gives the property for a key and the items for an index", () => {
    expect(childSchema(schema, "a")).toEqual({ type: "string" });
    expect(childSchema(schema, 0)).toEqual({ type: "integer" });
    expect(childSchema(schema, "b")).toBeUndefined();
    expect(childSchema(undefined, "a")).toBeUndefined();
  });
});

describe("inputKind", () => {
  const cases: { name: string; schema: JsonSchema | undefined; current: JsonValue; want: string }[] = [
    { name: "an enum", schema: { type: "string", enum: ["Always", "Never"] }, current: "Always", want: "enum" },
    { name: "a boolean", schema: { type: "boolean" }, current: false, want: "boolean" },
    { name: "an integer", schema: { type: "integer" }, current: 3, want: "integer" },
    { name: "a number", schema: { type: "number" }, current: 1.5, want: "number" },
    { name: "an int-or-string", schema: { type: ["integer", "string"] }, current: 80, want: "int-or-string" },
    { name: "a string", schema: { type: "string" }, current: "x", want: "string" },
    { name: "a string typed as a number", schema: { type: "string" }, current: 3, want: "string" },
    { name: "an untyped number", schema: {}, current: 3, want: "number" },
    { name: "an untyped boolean", schema: undefined, current: true, want: "boolean" },
    { name: "an untyped string", schema: undefined, current: "web", want: "string" },
    { name: "an untyped null", schema: undefined, current: null, want: "string" },
  ];
  for (const c of cases) {
    it(`edits ${c.name} as ${c.want}`, () => {
      expect(inputKind(c.schema, c.current)).toBe(c.want);
    });
  }
});

describe("formatInput", () => {
  it("shows strings as is, null as empty, and others as text", () => {
    expect(formatInput("web")).toBe("web");
    expect(formatInput(null)).toBe("");
    expect(formatInput(3)).toBe("3");
    expect(formatInput(false)).toBe("false");
    expect(formatInput({ a: 1 })).toBe('{"a":1}');
  });
});

describe("parseInput", () => {
  const cases: { kind: Parameters<typeof parseInput>[0]; text: string; want: JsonValue | undefined }[] = [
    { kind: "integer", text: "5", want: 5 },
    { kind: "integer", text: "-2", want: -2 },
    { kind: "integer", text: "1.5", want: undefined },
    { kind: "integer", text: "", want: undefined },
    { kind: "integer", text: "-", want: undefined },
    { kind: "number", text: "1.5", want: 1.5 },
    { kind: "number", text: "Infinity", want: undefined },
    { kind: "int-or-string", text: "8080", want: 8080 },
    { kind: "int-or-string", text: "http", want: "http" },
    { kind: "int-or-string", text: "25%", want: "25%" },
    { kind: "int-or-string", text: "", want: "" },
    { kind: "string", text: "3", want: "3" },
    { kind: "string", text: "", want: "" },
  ];
  for (const c of cases) {
    it(`reads ${JSON.stringify(c.text)} as ${c.kind}`, () => {
      expect(parseInput(c.kind, c.text)).toEqual(c.want);
    });
  }
});

describe("initialValue", () => {
  const cases: { schema: JsonSchema | undefined; want: JsonValue }[] = [
    { schema: { type: "string", default: "TCP", enum: ["UDP", "TCP"] }, want: "TCP" },
    { schema: { type: "string", enum: ["Always", "Never"] }, want: "Always" },
    { schema: { type: "object" }, want: {} },
    { schema: { type: "array" }, want: [] },
    { schema: { type: "integer" }, want: 0 },
    { schema: { type: "number" }, want: 0 },
    { schema: { type: "boolean" }, want: false },
    { schema: { type: ["integer", "string"] }, want: "" },
    { schema: { type: "string" }, want: "" },
    { schema: undefined, want: "" },
  ];
  for (const c of cases) {
    it(`starts ${JSON.stringify(c.schema)} as ${JSON.stringify(c.want)}`, () => {
      expect(initialValue(c.schema)).toEqual(c.want);
    });
  }

  it("fills the required fields of an object, also when the object has an empty default", () => {
    // containers の要素は、本物の OpenAPI で default が {}、必須が name。
    const container = {
      type: "object",
      default: {},
      required: ["name"],
      properties: { name: { type: "string", default: "" }, image: { type: "string" } },
    };
    expect(initialValue(container)).toEqual({ name: "" });
    const nested = { type: "object", required: ["template"], properties: { template: container } };
    expect(initialValue(nested)).toEqual({ template: { name: "" } });
    expect(initialValue({ ...container, default: { name: "x", image: "y" } })).toEqual({ name: "x", image: "y" });
  });
});

describe("missingFields", () => {
  it("lists the fields not in the value, required ones first, then in the schema's order", () => {
    const schema: JsonSchema = {
      type: "object",
      properties: { a: {}, b: {}, c: {}, d: {}, constructor: {} },
      required: ["c", "b"],
    };
    expect(missingFields(schema, { a: 1 })).toEqual(["b", "c", "d", "constructor"]);
    expect(missingFields(schema, { a: 1, b: 2, c: 3, d: 4, constructor: 5 })).toEqual([]);
    expect(missingFields(undefined, {})).toEqual([]);
  });
});
