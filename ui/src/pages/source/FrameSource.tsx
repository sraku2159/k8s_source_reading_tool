import { Button } from "@mantine/core";
import { useState, type ReactNode } from "react";
import { DisclosureGlyph } from "../../ui/Glyph";
import { framePlace } from "../../api/sourceFile";
import { SourcePane } from "./SourcePane";

/**
 * フレームの「ソース」の切り替えと、開いたときのソースコード。children（フレームの行のほかの部分）のあとに
 * ボタンを置き、開いたら下にソースコードを出す。開けるファイルのないフレームと、コンポーネントが分からないときは
 * ボタンを出さない。
 */
export function FrameSource({
  component,
  name,
  file,
  line,
  children,
}: {
  component: string | undefined;
  name: string;
  file: string;
  line: bigint;
  children?: ReactNode;
}) {
  const [open, setOpen] = useState(false);
  const available = component !== undefined && component !== "" && framePlace({ file }) === "file";
  return (
    <>
      {available ? (
        <>
          {" "}
          <Button
            size="compact-xs"
            variant="light"
            aria-expanded={open}
            aria-label={`${name} のソースコード`}
            onClick={() => setOpen((o) => !o)}
            leftSection={<DisclosureGlyph open={open} size="small" />}
          >
            ソース
          </Button>
        </>
      ) : null}
      {children}
      {available && open ? <SourcePane component={component} file={file} line={Number(line)} /> : null}
    </>
  );
}
