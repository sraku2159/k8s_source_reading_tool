import { describe, expect, it } from "vitest";
import { RecordingEndReason } from "../../gen/ui/v1/ui_pb";
import { describeEndReason } from "./recordingEnd";

describe("describeEndReason", () => {
  const known = Object.values(RecordingEndReason).filter(
    (r): r is RecordingEndReason => typeof r === "number" && r !== RecordingEndReason.UNSPECIFIED,
  );

  it.each(known.map((r) => [RecordingEndReason[r], r] as const))("describes %s", (_, reason) => {
    expect(describeEndReason(reason)).toMatch(/ため(（.+）)?$/);
  });

  it("returns nothing for an unknown reason", () => {
    expect(describeEndReason(RecordingEndReason.UNSPECIFIED)).toBeUndefined();
    expect(describeEndReason(99 as RecordingEndReason)).toBeUndefined();
  });
});
