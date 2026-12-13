import { describe, expect, it } from "vitest";
import { schemaUri } from "./schemaUri";

describe("schemaUri", () => {
  it.each([
    ["/v1/Pod", "kaidoku://schemas//v1/Pod.json"],
    ["apps/v1/Deployment", "kaidoku://schemas/apps/v1/Deployment.json"],
    ["networking.k8s.io/v1/Ingress", "kaidoku://schemas/networking.k8s.io/v1/Ingress.json"],
  ])("keeps the slashes of %s as they are", (id, want) => {
    expect(schemaUri(id)).toBe(want);
  });

  it("encodes characters other than the slashes", () => {
    expect(schemaUri("a b/v1/K#")).toBe("kaidoku://schemas/a%20b/v1/K%23.json");
  });
});
