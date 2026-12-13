import { useState, type FormEvent } from "react";
import { Link, useNavigate, useParams, useSearchParams } from "react-router";
import { SourcePane } from "../source/SourcePane";
import { codeSearch, dirCrumbs, joinPath, normalizePath, parentDir, parseLine, repositoryRoot } from "./code";
import { useSourceDir } from "./useSourceDir";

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
    <section aria-label="参照先のファイル">
      <h2>ソースコード</h2>
      <p>最後にビルドした参照先のファイルを開きます。</p>
      <OpenByPath key={file} file={file} />
      <nav aria-label="ディレクトリのたどり方">
        {dirCrumbs(dir).map((c, i, all) => (
          <span key={c.path}>
            {i > 0 ? " / " : null}
            {i === all.length - 1 ? (
              <span aria-current="location">{c.name}</span>
            ) : (
              <Link to={codeSearch(c.path)}>{c.name}</Link>
            )}
          </span>
        ))}
      </nav>
      <DirListing key={dir} component={component} dir={dir} openFile={file} />
      {file !== "" ? <SourcePane key={`${file}\n${line}`} component={component} file={file} line={line} /> : null}
    </section>
  );
}

function DirListing({ component, dir, openFile }: { component: string; dir: string; openFile: string }) {
  const listing = useSourceDir(component, dir);
  switch (listing.state) {
    case "loading":
      return <p>ディレクトリを読んでいます。</p>;
    case "failed":
      return <p role="alert">{listing.message}</p>;
    case "loaded":
      if (listing.entries.length === 0) {
        return <p>このディレクトリは空です。</p>;
      }
      return (
        <ul
          aria-label={`${dir === "" ? repositoryRoot : dir} の中身`}
          style={{ columns: "16em", listStyle: "none", padding: 0 }}
        >
          {listing.entries.map((e) => {
            const path = joinPath(dir, e.name);
            return (
              <li key={e.name}>
                {e.dir ? (
                  <Link to={codeSearch(path)}>{e.name}/</Link>
                ) : (
                  <Link to={codeSearch(dir, path)} aria-current={path === openFile ? "page" : undefined}>
                    {e.name}
                  </Link>
                )}
              </li>
            );
          })}
        </ul>
      );
  }
}

/** パスを打ち込んでファイルを開く欄。開くと、そのファイルのディレクトリも一覧する。 */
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
      <label>
        パスで開く{" "}
        <input
          value={input}
          onChange={(e) => setInput(e.target.value)}
          placeholder="pkg/controller/deployment/sync.go"
          size={50}
        />
      </label>{" "}
      <button type="submit" disabled={normalizePath(input) === ""}>
        開く
      </button>
    </form>
  );
}
