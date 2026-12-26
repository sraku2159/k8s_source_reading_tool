import { describe, expect, it } from "vitest";
import { readManifest, updateManifest, type FieldPath, type JsonObject, type ManifestEdit } from "./manifest";
import type { JsonValue } from "./schema";

/** kubectl と sigs.k8s.io/yaml の書き方（配列の - を字下げしない）。バックエンドのテンプレートもこの形。 */
const deployment = `apiVersion: apps/v1
kind: Deployment
metadata:
  name: web
  namespace: default
spec:
  replicas: 3
  selector:
    matchLabels:
      app: web
  template:
    metadata:
      labels:
        app: web
    spec:
      containers:
      - name: web
        image: nginx:1.27
`;

/** コメント、配列の字下げ、引用符、フロー、null を含む YAML。 */
const commented = `# 先頭のコメント
apiVersion: v1
kind: Pod
metadata:
  name: "web" # 名前
  labels: {app: web, tier: "front"}
spec:
  # コンテナ
  containers:
    - name: web
      image: 'nginx:1.27'
      ports:
        - containerPort: 80
      args: [--verbose, "-p", 8080]
  restartPolicy: Always
  enableServiceLinks: false
  priority: null
`;

/** 長い文字列、ブロックの文字列、空行を含む YAML。 */
const longLines = `apiVersion: v1
kind: ConfigMap

metadata:
  name: conf
  annotations:
    note: ${"long ".repeat(30).trim()}
data:
  script: |
    echo one
    echo two
`;

/** 字下げが4つの YAML。 */
const fourSpaces = `apiVersion: v1
kind: ConfigMap
metadata:
    name: conf
data:
    key: value
`;

const samples = { deployment, commented, longLines, fourSpaces };

/** 値の中の葉（オブジェクトと配列でない値）の位置と値をすべて並べる。 */
function leaves(value: JsonValue, path: FieldPath = []): [FieldPath, JsonValue][] {
  if (value !== null && typeof value === "object") {
    const entries: [string | number, JsonValue][] = Array.isArray(value)
      ? value.map((v, i) => [i, v])
      : Object.entries(value);
    return entries.flatMap(([k, v]) => leaves(v, [...path, k]));
  }
  return [[path, value]];
}

/** オブジェクトに変更を当てる（YAML を通さない、期待する結果）。 */
function applyToObject(value: JsonObject, edit: ManifestEdit): JsonObject {
  const root = structuredClone(value);
  let node: JsonValue = root;
  for (const key of edit.path.slice(0, -1)) {
    node = (node as Record<string | number, JsonValue>)[key];
  }
  const last = edit.path[edit.path.length - 1];
  if (edit.kind === "delete") {
    if (Array.isArray(node)) {
      node.splice(last as number, 1);
    } else {
      delete (node as JsonObject)[last];
    }
  } else {
    (node as Record<string | number, JsonValue>)[last] = edit.value;
  }
  return root;
}

function ok(text: string): JsonObject {
  const r = readManifest(text);
  if (r.state !== "ok") {
    throw new Error(`got ${r.state}, want ok`);
  }
  return r.value;
}

function update(text: string, edit: ManifestEdit): string {
  const r = updateManifest(text, edit);
  if (!r.ok) {
    throw new Error(`got failure ${r.message}, want ok`);
  }
  return r.text;
}

describe("readManifest", () => {
  it("reads the YAML as an object", () => {
    expect(ok(commented)).toEqual({
      apiVersion: "v1",
      kind: "Pod",
      metadata: { name: "web", labels: { app: "web", tier: "front" } },
      spec: {
        containers: [
          { name: "web", image: "nginx:1.27", ports: [{ containerPort: 80 }], args: ["--verbose", "-p", 8080] },
        ],
        restartPolicy: "Always",
        enableServiceLinks: false,
        priority: null,
      },
    });
  });

  it("reads an empty YAML, or one with only comments, as an empty object", () => {
    expect(ok("")).toEqual({});
    expect(ok("  \n")).toEqual({});
    expect(ok("# まだ何もない\n")).toEqual({});
  });

  const invalid: { name: string; text: string; problem: RegExp }[] = [
    { name: "an unclosed flow sequence", text: "a: [1\n", problem: /./ },
    { name: "a bad indentation", text: "a:\n  b: 1\n c: 2\n", problem: /./ },
    { name: "duplicate keys", text: "a: 1\na: 2\n", problem: /^同じキーが2つあります$/ },
    { name: "an alias without its anchor", text: "a: 1\nb: *x\n", problem: /対応するアンカーがない/ },
    { name: "multiple documents", text: "a: 1\n---\nb: 2\n", problem: /文書が2つ以上/ },
  ];
  for (const c of invalid) {
    it(`says it cannot read ${c.name}`, () => {
      const r = readManifest(c.text);
      expect(r.state).toBe("invalid");
      expect(r.state === "invalid" && r.problem).toMatch(c.problem);
      expect(r.state === "invalid" && r.message).toMatch(/at line \d+, column \d+|Unresolved alias/);
    });
  }

  it("keeps the YAML lines after the error, so that the message does not end with a colon", () => {
    const text = "a: 1\na: 2\n";
    const r = readManifest(text);
    expect(r.state === "invalid" && r.message).toMatch(/column 1:\n\na: 1\na: 2\n\^$/);
    const u = updateManifest(text, { kind: "delete", path: ["a"] });
    expect(!u.ok && u.message).toMatch(/\^$/);
  });

  it("says the root is not an object for a scalar or a list", () => {
    expect(readManifest("just text\n")).toEqual({ state: "not-object" });
    expect(readManifest("- a\n- b\n")).toEqual({ state: "not-object" });
  });
});

describe("updateManifest round trip", () => {
  for (const [name, text] of Object.entries(samples)) {
    it(`leaves the ${name} YAML unchanged when every value is written back as read`, () => {
      const ls = leaves(ok(text));
      expect(ls.length).toBeGreaterThan(3);
      for (const [path, value] of ls) {
        expect(update(text, { kind: "set", path, value })).toBe(text);
      }
    });
  }
});

describe("updateManifest", () => {
  const edits: { name: string; text: string; edit: ManifestEdit }[] = [
    { name: "a number", text: deployment, edit: { kind: "set", path: ["spec", "replicas"], value: 5 } },
    {
      name: "a string in an array item",
      text: deployment,
      edit: { kind: "set", path: ["spec", "template", "spec", "containers", 0, "image"], value: "httpd:2.4" },
    },
    {
      name: "a string that looks like a number",
      text: commented,
      edit: { kind: "set", path: ["metadata", "name"], value: "8080" },
    },
    { name: "a boolean", text: commented, edit: { kind: "set", path: ["spec", "enableServiceLinks"], value: true } },
    { name: "a null to a string", text: commented, edit: { kind: "set", path: ["spec", "priority"], value: "x" } },
    { name: "a new field", text: deployment, edit: { kind: "set", path: ["spec", "paused"], value: false } },
    {
      name: "a new array item",
      text: deployment,
      edit: { kind: "set", path: ["spec", "template", "spec", "containers", 1], value: { name: "", image: "" } },
    },
    {
      name: "a key into a flow map",
      text: commented,
      edit: { kind: "set", path: ["metadata", "labels", "x"], value: "y" },
    },
    {
      name: "an item of a flow sequence",
      text: commented,
      edit: { kind: "set", path: ["spec", "containers", 0, "args", 2], value: 9090 },
    },
    { name: "an empty object", text: deployment, edit: { kind: "set", path: ["metadata", "annotations"], value: {} } },
    { name: "a deleted field", text: commented, edit: { kind: "delete", path: ["spec", "restartPolicy"] } },
    {
      name: "a deleted array item",
      text: commented,
      edit: { kind: "delete", path: ["spec", "containers", 0, "args", 1] },
    },
    { name: "a deleted object", text: deployment, edit: { kind: "delete", path: ["spec", "selector"] } },
    { name: "a field of an empty YAML", text: "", edit: { kind: "set", path: ["apiVersion"], value: "v1" } },
  ];
  for (const c of edits) {
    it(`reads back the object with ${c.name} changed`, () => {
      expect(ok(update(c.text, c.edit))).toEqual(applyToObject(ok(c.text), c.edit));
    });
  }

  it("changes only the line of the value, keeping comments, order and quotes", () => {
    const got = update(commented, {
      kind: "set",
      path: ["spec", "containers", 0, "ports", 0, "containerPort"],
      value: 8080,
    });
    expect(got).toBe(commented.replace("containerPort: 80", "containerPort: 8080"));
    expect(update(commented, { kind: "set", path: ["metadata", "name"], value: "api" })).toBe(
      commented.replace('name: "web" # 名前', 'name: "api" # 名前'),
    );
  });

  it("changes only the replicas line of the template", () => {
    expect(update(deployment, { kind: "set", path: ["spec", "replicas"], value: 5 })).toBe(
      deployment.replace("replicas: 3", "replicas: 5"),
    );
  });

  it("follows the indentation of the YAML when it adds collections", () => {
    expect(
      update(deployment, { kind: "set", path: ["spec", "template", "spec", "containers", 1], value: { name: "b" } }),
    ).toBe(`${deployment}      - name: b\n`);
    expect(
      update(commented, { kind: "set", path: ["spec", "containers", 0, "ports", 1], value: { containerPort: 443 } }),
    ).toContain("      ports:\n        - containerPort: 80\n        - containerPort: 443\n");
    expect(update(fourSpaces, { kind: "set", path: ["metadata", "labels"], value: { app: "web" } })).toBe(
      fourSpaces.replace("    name: conf\n", "    name: conf\n    labels:\n        app: web\n"),
    );
  });

  it("drops the quotes of an empty string once it gets a value, but keeps chosen quotes", () => {
    const empty = update(deployment, { kind: "set", path: ["metadata", "generateName"], value: "" });
    expect(empty).toContain('  generateName: ""\n');
    expect(update(empty, { kind: "set", path: ["metadata", "generateName"], value: "web-" })).toContain(
      "  generateName: web-\n",
    );
    expect(update(commented, { kind: "set", path: ["spec", "containers", 0, "image"], value: "redis" })).toContain(
      "      image: 'redis'\n",
    );
  });

  it("writes an empty map in block style once it gets its first key", () => {
    const withEmpty = update(deployment, { kind: "set", path: ["metadata", "annotations"], value: {} });
    expect(withEmpty).toContain("  annotations: {}\n");
    expect(update(withEmpty, { kind: "set", path: ["metadata", "annotations", "note"], value: "a" })).toContain(
      "  annotations:\n    note: a\n",
    );
  });

  it("does not apply an edit through an alias, and says why", () => {
    const r = updateManifest("base: &b {x: 1}\nother: *b\n", { kind: "set", path: ["other", "x"], value: 2 });
    expect(r.ok).toBe(false);
    expect(!r.ok && r.message).toMatch(/other/);
  });

  it("does not apply an edit to YAML it cannot read", () => {
    expect(updateManifest("a: [1\n", { kind: "set", path: ["a"], value: 2 }).ok).toBe(false);
  });
});
