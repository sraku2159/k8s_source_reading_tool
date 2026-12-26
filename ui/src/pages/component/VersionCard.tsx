import { Anchor, Button, Group, Paper, Stack, Text } from "@mantine/core";
import { type ReactNode, useState } from "react";
import { Link } from "react-router";
import type { SourceEdit, TraceSummary } from "../../gen/ui/v1/ui_pb";
import { traceLabel, traceUrl } from "../trace/traceList";
import { formatDateTime } from "../../api/timestamp";
import { authorLabel, shortVersionId, tracesShownFirst } from "./editVersions";

/** バージョン1つの中身（ID、作った日時、作った人、メモ、コミット、書き換えたファイル）。children はその下に添えるもの。 */
export function VersionCard({ edit, children }: { edit: SourceEdit; children?: ReactNode }) {
  const author = authorLabel(edit.author);
  return (
    <Paper component="article" withBorder p="sm" radius="sm" aria-label={`バージョン ${shortVersionId(edit.id)}`}>
      <Stack gap={4}>
        <Group gap="sm" wrap="wrap">
          <Text size="sm" ff="monospace" fw={600}>
            バージョン {shortVersionId(edit.id)}
          </Text>
          <Text size="sm" c="dimmed">
            {formatDateTime(edit.createdAt)}
            {author ? ` に${author}が作成` : ""}
          </Text>
        </Group>
        {edit.note ? (
          <Text size="sm" style={{ overflowWrap: "anywhere" }}>
            {edit.note}
          </Text>
        ) : null}
        <Text size="sm" c="dimmed" style={{ overflowWrap: "anywhere" }}>
          コミット <span style={{ fontFamily: "var(--mantine-font-family-monospace)" }}>{edit.commit}</span>{" "}
          から書き換えたファイル（{edit.files.length} 件）
        </Text>
        <Stack component="ul" gap={0} m={0} pl="md" aria-label="書き換えたファイル">
          {edit.files.map((f) => (
            <Text component="li" key={f.path} size="sm" ff="monospace" style={{ overflowWrap: "anywhere" }}>
              {f.path}
            </Text>
          ))}
        </Stack>
        {children}
      </Stack>
    </Paper>
  );
}

/** バージョンで取ったトレースへのリンク。初めは新しい tracesShownFirst 件だけを出し、残りはボタンで出す。 */
export function VersionTraces({ traces }: { traces: readonly TraceSummary[] }) {
  const [all, setAll] = useState(false);
  const shown = all ? traces : traces.slice(0, tracesShownFirst);
  const rest = traces.length - shown.length;
  return (
    <Stack gap={4}>
      <Text size="sm">このバージョンで取ったトレース（{traces.length} 件）</Text>
      <Stack component="ul" gap={0} m={0} pl="md" aria-label="このバージョンで取ったトレース">
        {shown.map((t) => (
          <Text component="li" key={t.id} size="sm">
            <Anchor component={Link} to={traceUrl(t.id)} inherit>
              {traceLabel(t)}
            </Anchor>{" "}
            <Text component="span" size="sm" c="dimmed">
              {formatDateTime(t.startedAt)}
            </Text>
          </Text>
        ))}
      </Stack>
      {rest > 0 ? (
        <Group>
          <Button size="compact-sm" variant="subtle" onClick={() => setAll(true)}>
            残りの {rest} 件も出す
          </Button>
        </Group>
      ) : null}
    </Stack>
  );
}
