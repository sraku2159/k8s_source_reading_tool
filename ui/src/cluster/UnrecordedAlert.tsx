import { Alert, Text } from "@mantine/core";
import { describeUnrecorded, type Unrecorded } from "./useUnrecorded";

/** 起動を記録できなかったコンポーネントと理由。なければ何も出さない。 */
export function UnrecordedAlert({ unrecorded }: { unrecorded: readonly Unrecorded[] }) {
  return unrecorded.length > 0 ? (
    <Alert color="warning" title="起動を記録できませんでした">
      {unrecorded.map((p, i) => (
        <Text key={i} size="sm">
          {describeUnrecorded(p)}
        </Text>
      ))}
      <Text size="sm">起動は、記録に関係なく続けます。</Text>
    </Alert>
  ) : null;
}
