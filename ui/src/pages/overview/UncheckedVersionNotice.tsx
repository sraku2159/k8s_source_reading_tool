import { Alert } from "@mantine/core";
import type { SourceReleases } from "../../gen/ui/v1/release_pb";
import type { ComponentPins } from "./componentPins";
import { describeUnchecked } from "./releases";

/**
 * これから起動するバージョンに、ツールの定義をまだ確かめていないものがあるときの知らせ
 * （docs/decisions/0039-release-list-and-default.md）。起動は止めない。
 */
export function UncheckedVersionNotice({
  sources,
  ...planned
}: {
  sources: readonly SourceReleases[];
  version: string;
  pins: ComponentPins;
}) {
  const unchecked = describeUnchecked(sources, planned);
  return unchecked === undefined ? null : (
    <Alert color="warning" title="このツールでまだ確かめていないバージョンです">
      {unchecked}
      。起動はできますが、ビルドや起動に失敗したり、観測できない処理があったりすることがあります。起動したあと、「使える機能」のページで、使えない機能とその理由を見られます。
    </Alert>
  );
}
