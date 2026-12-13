import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import { FieldSchemaSchema, type FieldSchema } from "../../gen/ui/v1/ui_pb";
import { parseValue, toJsonSchema } from "./schema";

const field = (init: MessageInitShape<typeof FieldSchemaSchema>): FieldSchema => create(FieldSchemaSchema, init);

describe("parseValue", () => {
  const cases: { type: string; text: string; want: unknown }[] = [
    { type: "string", text: "Always", want: "Always" },
    { type: "string", text: "1", want: "1" },
    { type: "integer", text: "30", want: 30 },
    { type: "integer", text: "-2", want: -2 },
    { type: "integer", text: "1.5", want: undefined },
    { type: "integer", text: "abc", want: undefined },
    { type: "integer", text: "", want: undefined },
    { type: "number", text: "1.5", want: 1.5 },
    { type: "number", text: "Infinity", want: undefined },
    { type: "boolean", text: "true", want: true },
    { type: "boolean", text: "false", want: false },
    { type: "boolean", text: "yes", want: undefined },
    { type: "int-or-string", text: "8080", want: 8080 },
    { type: "int-or-string", text: "http", want: "http" },
    { type: "int-or-string", text: "25%", want: "25%" },
    { type: "object", text: '{"a":1}', want: { a: 1 } },
    { type: "object", text: "[1]", want: undefined },
    { type: "object", text: "null", want: undefined },
    { type: "object", text: "{", want: undefined },
    { type: "array", text: '["a"]', want: ["a"] },
    { type: "array", text: "{}", want: undefined },
    { type: "", text: "3", want: 3 },
    { type: "", text: "free text", want: "free text" },
  ];
  for (const c of cases) {
    it(`reads ${JSON.stringify(c.text)} as ${c.type || "untyped"}`, () => {
      expect(parseValue(c.type, c.text)).toEqual(c.want);
    });
  }
});

describe("toJsonSchema", () => {
  it("marks the root as draft-07 and converts an object with properties and required fields", () => {
    const root = field({
      type: "object",
      description: "Pod is a collection of containers.",
      fields: [
        { name: "apiVersion", type: "string", description: "APIVersion defines the versioned schema.", required: true },
        { name: "kind", type: "string", required: true },
        { name: "spec", type: "object", description: "Specification of the desired behavior." },
      ],
    });
    expect(toJsonSchema(root)).toEqual({
      $schema: "http://json-schema.org/draft-07/schema#",
      type: "object",
      description: "Pod is a collection of containers.",
      properties: {
        apiVersion: { type: "string", description: "APIVersion defines the versioned schema." },
        kind: { type: "string" },
        spec: { type: "object", description: "Specification of the desired behavior." },
      },
      required: ["apiVersion", "kind"],
    });
  });

  it("converts nested fields and array items recursively", () => {
    const root = field({
      type: "object",
      fields: [
        {
          name: "containers",
          type: "array",
          required: true,
          items: {
            type: "object",
            fields: [
              { name: "name", type: "string", required: true },
              {
                name: "ports",
                type: "array",
                items: { type: "object", fields: [{ name: "containerPort", type: "integer", required: true }] },
              },
            ],
          },
        },
        { name: "args", type: "array", items: { type: "string" } },
      ],
    });
    expect(toJsonSchema(root)).toEqual({
      $schema: "http://json-schema.org/draft-07/schema#",
      type: "object",
      properties: {
        containers: {
          type: "array",
          items: {
            type: "object",
            properties: {
              name: { type: "string" },
              ports: {
                type: "array",
                items: {
                  type: "object",
                  properties: { containerPort: { type: "integer" } },
                  required: ["containerPort"],
                },
              },
            },
            required: ["name"],
          },
        },
        args: { type: "array", items: { type: "string" } },
      },
      required: ["containers"],
    });
  });

  it("parses defaults and enums to the type of the field", () => {
    const root = field({
      type: "object",
      fields: [
        { name: "restartPolicy", type: "string", enum: ["Always", "OnFailure", "Never"], default: "Always" },
        { name: "replicas", type: "integer", default: "1" },
        { name: "ratio", type: "number", default: "0.5" },
        { name: "automount", type: "boolean", default: "false" },
        { name: "mode", type: "integer", enum: ["420", "511"] },
        { name: "labels", type: "object", default: "{}" },
        { name: "finalizers", type: "array", default: "[]", items: { type: "string" } },
      ],
    });
    expect(toJsonSchema(root).properties).toEqual({
      restartPolicy: { type: "string", enum: ["Always", "OnFailure", "Never"], default: "Always" },
      replicas: { type: "integer", default: 1 },
      ratio: { type: "number", default: 0.5 },
      automount: { type: "boolean", default: false },
      mode: { type: "integer", enum: [420, 511] },
      labels: { type: "object", default: {} },
      finalizers: { type: "array", default: [], items: { type: "string" } },
    });
  });

  it("drops defaults and enum values that do not fit the type", () => {
    const root = field({
      type: "object",
      fields: [
        { name: "replicas", type: "integer", default: "many" },
        { name: "flag", type: "boolean", enum: ["true", "maybe"] },
      ],
    });
    expect(toJsonSchema(root).properties).toEqual({
      replicas: { type: "integer" },
      flag: { type: "boolean", enum: [true] },
    });
  });

  it("allows an integer or a string for int-or-string, and any value for an untyped field", () => {
    const root = field({
      type: "object",
      fields: [
        { name: "targetPort", type: "int-or-string", default: "80" },
        { name: "maxSurge", type: "int-or-string", default: "25%" },
        { name: "value", type: "", description: "Any value." },
      ],
    });
    expect(toJsonSchema(root).properties).toEqual({
      targetPort: { type: ["integer", "string"], default: 80 },
      maxSurge: { type: ["integer", "string"], default: "25%" },
      value: { description: "Any value." },
    });
  });

  it("returns only the draft marker for an empty schema", () => {
    expect(toJsonSchema(field({}))).toEqual({ $schema: "http://json-schema.org/draft-07/schema#" });
  });
});
