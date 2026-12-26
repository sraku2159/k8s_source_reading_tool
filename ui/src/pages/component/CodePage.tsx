import { Anchor, Button, Group, Paper, Stack, Text, TextInput, Title } from "@mantine/core";
import { useState, type FormEvent } from "react";
import { Link, useNavigate, useParams, useSearchParams } from "react-router";
import { Glyph } from "../../ui/Glyph";
import { actionIcons } from "../../ui/icons";
import { SourcePane } from "../source/SourcePane";
import { codeSearch, dirCrumbs, joinPath, normalizePath, parentDir, parseLine, repositoryRoot } from "./code";
import { Loading } from "../../ui/Loading";
import { useSourceDir } from "./useSourceDir";
import { FailureAlert } from "../../ui/FailureAlert";

/**
 * コンポーネントのソースコード（要件の「コンポーネントのソースコードを一覧から開く」）。最後にビルドした参照先の
 * ディレクトリをたどり、ファイルを選ぶと、スタックのフレームから開くのと同じ枠（定義、実装と呼び出し元の一覧、
 * permalink、行の周辺情報）で開く。パスを打ち込んで開くこともできる。位置は検索部分（dir、file、line）に持つ。
 */
export function CodePage() {
  const { component = "" } = useParams();
  const [params] = useSearchParams();
  const dir = normalizePath(params.get("dir") ?? "");
  const file = normalizePath(params.get("file") ?? "");
  const line = parseLine(params.get("line"));
  return (
    <Stack component="section" aria-label="参照先のファイル" gap="sm">
      <Title order={2} size="h3">
        ソースコード
      </Title>
      <Text size="sm" c="dimmed">
        最後にビルドした参照先のファイルを開きます。
      </Text>
      <OpenByPath key={file} file={file} />
      <Paper withBorder p="sm" radius="sm">
        <Stack gap="xs">
          <Text component="nav" aria-label="ディレクトリのたどり方" ff="monospace" size="sm" fw={600}>
            {dirCrumbs(dir).map((c, i, all) => (
              <span key={c.path}>
                {i > 0 ? " / " : null}
                {i === all.length - 1 ? (
                  <span aria-current="location">{c.name}</span>
                ) : (
                  <Anchor component={Link} to={codeSearch(c.path)} inherit>
                    {c.name}
                  </Anchor>
                )}
              </span>
            ))}
          </Text>
          <DirListing key={dir} component={component} dir={dir} openFile={file} />
        </Stack>
      </Paper>
      {file !== "" ? <SourcePane key={`${file}\n${line}`} component={component} file={file} line={line} /> : null}
    </Stack>
  );
}

function DirListing({ component, dir, openFile }: { component: string; dir: string; openFile: string }) {
  const listing = useSourceDir(component, dir);
  switch (listing.state) {
    case "loading":
      return <Loading>ディレクトリを読んでいます。</Loading>;
    case "failed":
      return <FailureAlert failure={listing.failure} />;
    case "loaded":
      if (listing.entries.length === 0) {
        return <Text size="sm">このディレクトリは空です。</Text>;
      }
      return (
        <Text
          component="ul"
          aria-label={`${dir === "" ? repositoryRoot : dir} の中身`}
          ff="monospace"
          size="sm"
          m={0}
          p={0}
          style={{ columns: "16em", listStyle: "none" }}
        >
          {listing.entries.map((e) => {
            const path = joinPath(dir, e.name);
            return (
              <li key={e.name} style={{ overflowWrap: "anywhere" }}>
                {e.dir ? (
                  <Anchor component={Link} to={codeSearch(path)} inherit fw={600}>
                    {e.name}/
                  </Anchor>
                ) : (
                  <Anchor
                    component={Link}
                    to={codeSearch(dir, path)}
                    inherit
                    aria-current={path === openFile ? "page" : undefined}
                    fw={path === openFile ? 700 : undefined}
                    underline={path === openFile ? "always" : "hover"}
                  >
                    {e.name}
                  </Anchor>
                )}
              </li>
            );
          })}
        </Text>
      );
  }
}

/** パスを打ち込んでファイルを開く入力。開くと、そのファイルのディレクトリも一覧する。 */
function OpenByPath({ file }: { file: string }) {
  const navigate = useNavigate();
  const [input, setInput] = useState(file);
  const submit = (e: FormEvent) => {
    e.preventDefault();
    const path = normalizePath(input);
    if (path !== "") {
      void navigate(codeSearch(parentDir(path), path));
    }
  };
  return (
    <form onSubmit={submit}>
      <Group gap="xs" align="flex-end">
        <TextInput
          label="パスで開く"
          size="xs"
          value={input}
          onChange={(e) => setInput(e.currentTarget.value)}
          placeholder="pkg/controller/deployment/sync.go"
          styles={{ input: { fontFamily: "var(--mantine-font-family-monospace)" } }}
          style={{ flex: "1 1 24em", maxWidth: "40em" }}
        />
        <Button
          leftSection={<Glyph icon={actionIcons.openFile} />}
          type="submit"
          disabled={normalizePath(input) === ""}
        >
          開く
        </Button>
      </Group>
    </form>
  );
}
