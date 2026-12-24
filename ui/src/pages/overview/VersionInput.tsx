import { Autocomplete, Badge, Group, Text, type AutocompleteProps } from "@mantine/core";
import { useMemo } from "react";
import type { Release } from "../../gen/ui/v1/release_pb";
import { filterReleases, releaseOptions } from "./releases";

/** releases（新しいものから順）から選ぶか、参照先（タグ、ブランチ、コミット）を手で書く、バージョンの入力。 */
export function VersionInput({
  releases,
  ...input
}: { releases: readonly Release[] } & Pick<
  AutocompleteProps,
  "label" | "description" | "placeholder" | "value" | "disabled" | "onChange" | "maw"
>) {
  const options = useMemo(() => releaseOptions(releases), [releases]);
  const latest = releases[0]?.tag;
  const unchecked = useMemo(() => new Set(releases.filter((r) => r.unchecked).map((r) => r.tag)), [releases]);
  return (
    <Autocomplete
      {...input}
      data={options}
      filter={filterReleases}
      maxDropdownHeight={280}
      renderOption={({ option }) => (
        <Group gap="xs">
          <Text size="sm" inherit>
            {option.value}
          </Text>
          {option.value === latest ? (
            <Badge size="xs" variant="light" color="info">
              最新
            </Badge>
          ) : null}
          {unchecked.has(option.value) ? (
            <Badge size="xs" variant="light" color="warning">
              まだ確かめていない
            </Badge>
          ) : null}
        </Group>
      )}
    />
  );
}
