import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import { TraceSchema } from "../../gen/ui/v1/ui_pb";
import { originOf } from "./origin";

const steps = [
  { id: "s1", extracted: { key: "/registry/ipaddresses/10.96.0.7", requester: "system:apiserver" } },
  { id: "s2", extracted: { key: "/registry/services/specs/default/web", requester: "system:admin" } },
  { id: "s3" },
];

describe("originOf", () => {
  it.each<[string, MessageInitShape<typeof TraceSchema>["result"], ReturnType<typeof originOf>]>([
    ["a recording that is not finished", undefined, undefined],
    ["a trace without the origin", {}, undefined],
    ["an origin whose step is not in the trace", { origin: { step: "s9", name: "web" } }, undefined],
    [
      "a namespaced object",
      { origin: { step: "s2", namespace: "default", name: "web" } },
      {
        name: "default/web",
        stepId: "s2",
        order: 2,
        key: "/registry/services/specs/default/web",
        requester: "system:admin",
      },
    ],
    [
      "a cluster-scoped object on a step without values",
      { origin: { step: "s3", name: "team-a" } },
      { name: "team-a", stepId: "s3", order: 3, key: undefined, requester: undefined },
    ],
  ])("%s", (_, result, want) => {
    expect(originOf(create(TraceSchema, { steps, result }))).toEqual(want);
  });
});
