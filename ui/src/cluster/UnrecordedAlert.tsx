import { Alert, Text } from "@mantine/core";
import { ErrorDetail } from "../ui/ErrorDetail";
import { describeUnrecorded, type Unrecorded } from "./useUnrecorded";

/** 起動を記録できなかったコンポーネントと理由。なければ何も出さない。 */
export function UnrecordedAlert({ unrecorded }: { unrecorded: readonly Unrecorded[] }) {
  return unrecorded.length > 0 ? (
    <Alert color="warning" title="起動を記録できませんでした">
      {unrecorded.map((p, i) => (
        <div key={i}>
          <Text size="sm">{describeUnrecorded(p)}</Text>
          <ErrorDetail text={p.error} />
        </div>
      ))}
      <Text size="sm">起動は、記録に関係なく続けます。</Text>
    </Alert>
  ) : null;
}
