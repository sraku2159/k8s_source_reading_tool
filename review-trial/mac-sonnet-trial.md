# 新しいレビューを Mac の Sonnet で試す手順

過去の PR 3本を、視点を分けた新しいレビューの形で Sonnet に見せ、見つける力とトークンを測る。前に Opus で同じ4回を動かしたので、入力はそのときと同じものにする。

## 0. 守ること

- push、PR、Issue、コメント、クラスタの起動はしない。
- いまの作業フォルダ（checkout、変更中のファイル、ブランチ）は変えない。作るものはすべて一時フォルダに置く。
- この手順書を一時フォルダに置かない。Sonnet に渡すのは手順3の文だけ。Sonnet への文に、自分の考えやほかの視点の結果を足さない。
- 採点はあとで別に行うので、あとで直した不具合や Issue を調べない。3本の PR のコメント、そのあとの commit と PR も見ない。
- Sonnet は4回だけ動かす。結果が悪くても、文を変えたり、動かし直したりしない。
- トークンの合計（起動の分を除く）は20万まで。超えそうなら止めて報告する。
- サブエージェントは使わない。
- コマンドが思ったとおりに動かないときは、同じ失敗を繰り返さずに、起きたことを報告する。

動かす4回:

| 順 | PR | 視点 | commit（main に入ったもの） |
| --- | --- | --- | --- |
| 1 | #626 | failure（失敗と順番） | 3a4ba1f0c3d5fe79d4772342503e827bee59f19e |
| 2 | #139 | contract（差分の外の約束） | bca9eaf913f6a5a2e0f22722d3d50f2f9f21daf7 |
| 3 | #301 | failure（失敗と順番） | ae2bd17d18a81b70ddcbfa0bbfba557f25d6ab98 |
| 4 | #301 | contract（差分の外の約束） | ae2bd17d18a81b70ddcbfa0bbfba557f25d6ab98 |

## 1. 一時フォルダとファイルを作る

`git worktree` ではなく `git archive` でソースを取り出す。前の比較がこの方法で、リポジトリの `.git` に何も足さずに済む。Sonnet に見えるのも、その commit のソースだけになる。

コマンドは bash で動かす（zsh では、ファイルに書いて `bash ファイル` で動かす）。リポジトリのルートから始める。シェルの変数は次のコマンドに残らないことがあるので、一時フォルダのパスを控えて、以降の `WORK=` に書く。

```bash
WORK=$(cd "$(mktemp -d)" && pwd -P); echo "WORK=$WORK"; mkdir "$WORK/pack" "$WORK/lens"
for c in 3a4ba1f0c3d5fe79d4772342503e827bee59f19e bca9eaf913f6a5a2e0f22722d3d50f2f9f21daf7 ae2bd17d18a81b70ddcbfa0bbfba557f25d6ab98; do git cat-file -e "$c" && echo "ある $c"; done
```

commit がなければ `git fetch origin main` を1回だけ行う（作業フォルダのファイルは変わらない）。

次の6つのファイルを、書いてあるとおりに作る。

`$WORK/pack/go.mod`

```text
module pack

go 1.27.5

require golang.org/x/tools v0.54.0

require (
	golang.org/x/mod v0.44.0 // indirect
	golang.org/x/sync v0.25.0 // indirect
)
```

`$WORK/pack/go.sum`

```text
github.com/google/go-cmp v0.6.0 h1:ofyhxvXcZhMsU5ulbFiLKl/XBFqE1GSq7atu8tAmTRI=
github.com/google/go-cmp v0.6.0/go.mod h1:17dUlkBOakJ0+DkrSSNjCkIjxS6bF9zb3elmeNGIjoY=
golang.org/x/mod v0.44.0 h1:hg0fDBZ88WVX4qybWUskhnZCKlW/QT+FsC6RL0a8DhQ=
golang.org/x/mod v0.44.0/go.mod h1:xvLutBHi5/CniiRvjdOQFmiqkA+6W75eqB/YrRpUnVo=
golang.org/x/sync v0.25.0 h1:dJnifr0nMV8/SBnBvdo4eSGGnrc3O4FFx6IqvtLcmRs=
golang.org/x/sync v0.25.0/go.mod h1:sUUOizhqBxiL6pEWpqNLUiaJn1ShEbZ6BBqskPbjZm0=
golang.org/x/tools v0.54.0 h1:tT+OZzQ57B3lzu8qJEP7Wuw9EENlPGHJp/r5wQk2JYY=
golang.org/x/tools v0.54.0/go.mod h1:yM00D0osYal/XCryfZXls84vNTsvWhi1iUF433evBo8=
```

`$WORK/pack/main.go`（差分から、視点ごとに読むファイルを作る道具。モデルは使わない）

````go
// pack は、差分から視点ごとに読むファイルを作る。モデルは使わない。
//   pack <src> <base..の差分ファイル> <視点 failure|contract> <上限バイト>
package main

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/printer"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/tools/go/packages"
)

type hunk struct{ lo, hi int }

func changed(diff string) map[string][]hunk {
	out := map[string][]hunk{}
	var f string
	n := 0
	re := regexp.MustCompile(`^@@ -\S+ \+(\d+)`)
	for _, l := range strings.Split(diff, "\n") {
		switch {
		case strings.HasPrefix(l, "+++ "):
			f = strings.TrimPrefix(strings.TrimPrefix(l, "+++ "), "b/")
		case strings.HasPrefix(l, "@@"):
			n, _ = strconv.Atoi(re.FindStringSubmatch(l)[1])
		case strings.HasPrefix(l, "+"):
			out[f] = append(out[f], hunk{n, n})
			n++
		case strings.HasPrefix(l, "-"):
			out[f] = append(out[f], hunk{n, n})
		default:
			n++
		}
	}
	return out
}

func main() {
	src, _ := filepath.Abs(os.Args[1])
	d, err := os.ReadFile(os.Args[2])
	if err != nil {
		panic(err)
	}
	lens := os.Args[3]
	limit, _ := strconv.Atoi(os.Args[4])
	ch := changed(string(d))
	fset := token.NewFileSet()
	cfg := &packages.Config{Dir: src, Fset: fset, Env: append(os.Environ(), "GOFLAGS=-mod=mod", "GOWORK=off"),
		Mode: packages.NeedName | packages.NeedFiles | packages.NeedSyntax | packages.NeedTypes | packages.NeedTypesInfo | packages.NeedImports | packages.NeedDeps}
	pkgs, err := packages.Load(cfg, "./internal/...", "./cmd/...")
	if err != nil {
		panic(err)
	}
	type decl struct {
		fd  *ast.FuncDecl
		pkg *packages.Package
	}
	decls := map[string]decl{} // types.Func.FullName → 宣言
	var ifaces []*types.TypeName
	ifaceDoc := map[types.Object]*ast.Field{}
	packages.Visit(pkgs, nil, func(p *packages.Package) {
		if p.TypesInfo == nil {
			return
		}
		for _, f := range p.Syntax {
			for _, dd := range f.Decls {
				if fd, ok := dd.(*ast.FuncDecl); ok {
					if o, ok := p.TypesInfo.Defs[fd.Name].(*types.Func); ok {
						decls[o.FullName()] = decl{fd, p}
					}
				}
			}
			if strings.Contains(p.PkgPath, "/internal/core/port") {
				ast.Inspect(f, func(n ast.Node) bool {
					if ts, ok := n.(*ast.TypeSpec); ok {
						if it, ok := ts.Type.(*ast.InterfaceType); ok {
							ifaces = append(ifaces, p.TypesInfo.Defs[ts.Name].(*types.TypeName))
							for _, m := range it.Methods.List {
								for _, nm := range m.Names {
									ifaceDoc[p.TypesInfo.Defs[nm]] = m
								}
							}
						}
					}
					return true
				})
			}
		}
	})
	rel := func(pos token.Pos) string {
		p := fset.Position(pos)
		f := p.Filename
		if r, err := filepath.Rel(src, f); err == nil && !strings.HasPrefix(r, "..") {
			f = r
		} else if i := strings.Index(f, "/src/"); i >= 0 && !strings.Contains(f, "/mod/") {
			f = "GOROOT" + f[i:]
		} else if i := strings.Index(f, "/mod/"); i >= 0 {
			f = f[i+5:]
		}
		return fmt.Sprintf("%s:%d", f, p.Line)
	}
	show := func(n ast.Node) string {
		var b bytes.Buffer
		if fd, ok := n.(*ast.FuncDecl); ok {
			_ = printer.Fprint(&b, fset, fd)
		} else {
			_ = printer.Fprint(&b, fset, n)
		}
		return b.String()
	}
	var touched []*types.Func
	touchedSet := map[*types.Func]bool{}
	called := map[*types.Func]int{}
	callers := map[*types.Func][]*types.Func{}
	for _, p := range pkgs {
		for _, f := range p.Syntax {
			name := fset.Position(f.Pos()).Filename
			r, _ := filepath.Rel(src, name)
			if strings.HasSuffix(r, "_test.go") || strings.Contains(r, "/gen/") {
				continue
			}
			hs := ch[r]
			for _, dd := range f.Decls {
				fd, ok := dd.(*ast.FuncDecl)
				if !ok {
					continue
				}
				self, _ := p.TypesInfo.Defs[fd.Name].(*types.Func)
				lo, hi := fset.Position(fd.Pos()).Line, fset.Position(fd.End()).Line
				lines := map[int]bool{}
				for _, h := range hs {
					if h.lo >= lo && h.lo <= hi {
						lines[h.lo] = true
					}
				}
				if len(lines) > 0 {
					touched = append(touched, self)
					touchedSet[self] = true
				}
				ast.Inspect(fd, func(n ast.Node) bool {
					id, ok := n.(*ast.Ident)
					if !ok {
						return true
					}
					o, ok := p.TypesInfo.Uses[id].(*types.Func)
					if !ok {
						return true
					}
					o = o.Origin()
					callers[o] = append(callers[o], self)
					if lines[fset.Position(id.Pos()).Line] {
						called[o]++
					}
					return true
				})
			}
		}
	}
	var out strings.Builder
	seen := map[string]bool{}
	add := func(title, body string) {
		if seen[title] || out.Len()+len(body) > limit {
			return
		}
		seen[title] = true
		fmt.Fprintf(&out, "\n### %s\n```go\n%s\n```\n", title, body)
	}
	// どちらの視点にも: 変えたメソッドが満たす port の interface の約束
	for _, t := range touched {
		sig := t.Type().(*types.Signature)
		if sig.Recv() == nil {
			continue
		}
		for _, tn := range ifaces {
			it, ok := tn.Type().Underlying().(*types.Interface)
			if !ok || it.NumMethods() == 0 {
				continue
			}
			rt := sig.Recv().Type()
			if !types.Implements(rt, it) && !types.Implements(types.NewPointer(rt), it) {
				continue
			}
			for i := 0; i < it.NumMethods(); i++ {
				if m := it.Method(i); m.Name() == t.Name() && ifaceDoc[m] != nil {
					add("約束 "+tn.Name()+"."+m.Name()+" "+rel(m.Pos()), ifaceDoc[m].Doc.Text()+show(ifaceDoc[m]))
				}
			}
		}
	}
	if lens == "failure" {
		for _, t := range touched { // 呼び出し元
			for _, c := range callers[t] {
				if c != nil && !touchedSet[c] {
					if dd, ok := decls[c.FullName()]; ok {
						add("呼び出し元 "+rel(dd.fd.Pos())+" → "+t.Name(), show(dd.fd))
					}
				}
			}
		}
		// port 越しに呼ぶ側: 同じ名前の interface のメソッドを使う所
		for _, t := range touched {
			for m := range ifaceDoc {
				if m.Name() != t.Name() || t.Type().(*types.Signature).Recv() == nil {
					continue
				}
				mf, ok := m.(*types.Func)
				if !ok || !seen["約束 "+ownerName(ifaces, mf)+"."+m.Name()+" "+rel(m.Pos())] {
					continue
				}
				for _, c := range callers[mf] {
					if c != nil && !touchedSet[c] && strings.Contains(c.Pkg().Path(), "/core/usecase") {
						if dd, ok := decls[c.FullName()]; ok {
							add("port 越しに使う側 "+rel(dd.fd.Pos())+" → "+t.Name(), show(dd.fd))
						}
					}
				}
			}
		}
	} else {
		skip := regexp.MustCompile(`^(fmt|errors|strings|strconv|sort|slices|maps|testing|log|cmp|math|time|sync|unicode)$`)
		var fs []*types.Func
		for o := range called {
			if o.Pkg() != nil && !skip.MatchString(o.Pkg().Path()) && !touchedSet[o] {
				fs = append(fs, o)
			}
		}
		// 外部のライブラリを先に、呼ぶ数の少ないものから
		ext := func(o *types.Func) int {
			if strings.Contains(o.Pkg().Path(), "k8s_source_reading_tool") {
				return 1
			}
			return 0
		}
		sort.Slice(fs, func(i, j int) bool {
			if a, b := ext(fs[i]), ext(fs[j]); a != b {
				return a < b
			}
			return fs[i].FullName() < fs[j].FullName()
		})
		for _, o := range fs {
			if dd, ok := decls[o.FullName()]; ok {
				s := show(dd.fd)
				if ls := strings.Split(s, "\n"); len(ls) > 90 {
					s = strings.Join(ls[:90], "\n") + "\n// …"
				}
				add("使っているもの "+o.FullName()+" "+rel(dd.fd.Pos()), s)
			}
		}
	}
	fmt.Print(out.String())
	fmt.Fprintln(os.Stderr, lens, "変えた関数", len(touched), "節", len(seen), "バイト", out.Len())
}

func ownerName(ts []*types.TypeName, m *types.Func) string {
	for _, tn := range ts {
		if it, ok := tn.Type().Underlying().(*types.Interface); ok {
			for i := 0; i < it.NumMethods(); i++ {
				if it.Method(i) == m {
					return tn.Name()
				}
			}
		}
	}
	return ""
}
````

`$WORK/lens/failure.md`

```text
視点: 途中の失敗と順番。これだけを見る。
読むもの: <DIR>/func.diff（変えた関数の全体）、<DIR>/failure.md（約束、呼び出し元、port 越しに使う側）。足りないときだけ <DIR>/src のファイルを3つまで。
変えた関数ごとに、次の4つを当てはめ、使う側の動きが約束どおりかを確かめる。
1. 途中の1行が失敗するか、相手が先に終わる
2. 取り消し、時間切れ、つなぎ直しが間に入る
3. もう1つの呼び出しが、この関数の途中に割り込む
4. 遅れて、重なって、または順番が入れ替わって届く
```

`$WORK/lens/contract.md`

```text
視点: 差分の外の約束。これだけを見る。
読むもの: <DIR>/func.diff（変えた関数の全体）、<DIR>/contract.md（満たすべき約束と、使っている関数の中身）。足りないときだけ <DIR>/src か GOROOT のファイルを3つまで。
変えたコードが前提にしていることを書き出し、1つずつ、約束か使っている関数の中身と照らす。
1. 使っている関数は、本当にその値、その順、その誤りを返すか。先に別の処理をしていないか
2. 呼ばれるはずのメソッドが、本当に呼ばれるか（埋め込み、型の昇格、interface の判定）
3. 相手の決まり（Go のコンパイラ、カーネル、外部ツール）のうち、扱っていない場合はないか
4. 返す値は、使う側の約束を、入力のすべての場合で満たすか
```

`$WORK/lens/common.md`

```text
報告は JSON の配列だけを返す。候補は多くても3つ。なければ []。
{"file":"パス:行","when":"起きる条件","result":"起きる結果","evidence":"根拠にした行（渡されたファイルの パス:行 と、その行の写し）","test":"今のコードで落ち、直せば通る Go のテストのファイル全体（置く場所を1行目のコメントに書く）。テストで書けないなら空","why_no_test":"test が空の理由"}
- when は、具体的な入力か呼び出しの順番で書く。書けない候補は出さない。
- PR の本文が「対象外」「残る制限」と書いたことは出さない。
```

## 2. 渡すファイルを作る

リポジトリのルートで動かす。`GOOS=linux GOARCH=amd64` は、Linux 用のコードも含めて前と同じ結果にするためで、Mac でもこのまま使う。

```bash
WORK=ここに控えたパス
export GOTOOLCHAIN=go1.27.5
(cd "$WORK/pack" && go build -o ../packbin .)
prep() {
  D="$WORK/$1"; mkdir -p "$D/src"; git archive "$2" | tar x -C "$D/src"
  set -- "$1" "$2" '*.go' '*.c' ':!*_test.go' ':!*.pb.go' ':!experiments' ':!*/testdata/*'
  n=$1; c=$2; shift 2
  git -c diff.noprefix=false -c diff.mnemonicPrefix=false show --no-ext-diff --no-color --abbrev=8 --format= -W "$c" -- "$@" > "$D/func.diff"
  git -c diff.noprefix=false -c diff.mnemonicPrefix=false show --no-ext-diff --no-color --abbrev=8 --format= "$c" -- "$@" > "$WORK/sel-$n.diff"
  gh api "repos/sraku2159/k8s_source_reading_tool/pulls/$n" --jq '"## \(.number) \(.title)\n\(.body)\n"' | sed -E 's/#[0-9]+/#N/g' > "$D/pr.md"
  for l in failure contract; do
    GOOS=linux GOARCH=amd64 CGO_ENABLED=0 "$WORK/packbin" "$D/src" "$WORK/sel-$n.diff" "$l" 40000 > "$D/$l.md"
  done
}
prep 626 3a4ba1f0c3d5fe79d4772342503e827bee59f19e
prep 139 bca9eaf913f6a5a2e0f22722d3d50f2f9f21daf7
prep 301 ae2bd17d18a81b70ddcbfa0bbfba557f25d6ab98
```

前の比較と同じかを確かめる。

```bash
WORK=ここに控えたパス
cd "$WORK" && shasum -a 256 -c <<'EOF'
4d0fc9a2c7529fbd882d5f7284c9d455414b036038215c19525f847116b73b0c  626/func.diff
07e9592cf10526244c75eb1923684d584048b05aba753045681cf0f2698ca8ad  626/pr.md
d5ba623f4779716230ec8dcdcd295649a5d41e30ddee516408c5f06241631dee  626/failure.md
98d518f10ea2f294b9be6bd4f8b2a8d04a0ecb87a28422017c22afc24247acfb  626/contract.md
0e9fb25ac92b736b3a8f982c7b6810525516d97b8a3b4a433854cade4dc29557  139/func.diff
ec23998a488a7031d5099762180fbcd588ef9cabbef6b827fbb77676582fa9eb  139/pr.md
c0b2454a27d7431b1bb574f82d68b25a5708c592239c29fd69d4cc497467399e  139/failure.md
0037f3af374a9a750b053fc64930f0b833d1f1982c185dc75e318d63bde45b5b  139/contract.md
bf2436c6caac2fab66ca940164165b2545050e97b072dc80dea18363699a2804  301/func.diff
e751ea64a11cd95f979181976008fe5e5e319b0b83b29296204f18b92ba59f57  301/pr.md
b94b7af9fe4de367b5a5ebd534580cdf78d77a0cdb1742934e8f3df0d9522483  301/failure.md
46e3ab1fa3374cbdf91a60ce90c9f362af5e27d2d046965389f6814542efbe08  301/contract.md
EOF
```

12個とも `OK` になれば同じ。違うファイルがあれば、`wc -c` の大きさを見る。空か、大きさが下の表から1割以上違えば、進まずに報告する。それより小さい違いなら、どのファイルが違ったかを報告に書いて進む。

| PR | func.diff | pr.md | failure.md | contract.md |
| --- | --- | --- | --- | --- |
| #626 | 7042 | 3155 | 7014 | 1502 |
| #139 | 27586 | 3036 | 20259 | 5199 |
| #301 | 31500 | 3834 | 3224 | 7440 |

## 3. Sonnet に渡す文

視点の指示と報告の形をつなぎ、`<DIR>` を PR のフォルダに置き換えたものが全文。ほかには何も足さない。

```bash
WORK=ここに控えたパス
for n in 626 139 301; do for l in failure contract; do
  cat "$WORK/lens/$l.md" "$WORK/lens/common.md" | sed "s#<DIR>#$WORK/$n#g" > "$WORK/ask-$n-$l.txt"
done; done
cat "$WORK/ask-626-failure.txt"
```

## 4. 動かす

次の2つのファイルを作る。

`$WORK/run.sh`

```bash
#!/bin/bash
# run.sh <作業するフォルダ> <文のファイル> <結果のファイル>
cd "$1" || exit 1
claude -p --model sonnet --safe-mode --tools Read,Grep,Glob --permission-prompts none \
  --add-dir "$(GOTOOLCHAIN=go1.27.5 go env GOROOT)" --no-session-persistence --max-budget-usd 0.50 \
  --output-format stream-json --verbose < "$2" > "$3" 2> "$3.err"
echo "終了コード $?"
```

`$WORK/usage.py`

```python
import json, sys
def read(path):
    model, last, tools, res = None, None, 0, {}
    for line in open(path):
        try: e = json.loads(line)
        except ValueError: continue
        if e.get('type') == 'system' and e.get('subtype') == 'init': model = e['model']
        if e.get('type') == 'assistant':
            last = e['message']['usage']
            tools += sum(c.get('type') == 'tool_use' for c in e['message']['content'])
        if e.get('type') == 'result': res = e
    u = res.get('usage', {})
    inp = lambda x: sum(x.get(k) or 0 for k in ('input_tokens', 'cache_creation_input_tokens', 'cache_read_input_tokens'))
    return dict(model=model, end=res.get('subtype'), error=res.get('is_error'), turns=res.get('num_turns'), tools=tools,
                size=inp(last or {}) + (u.get('output_tokens') or 0), all_input=inp(u), output=u.get('output_tokens'),
                usd=res.get('total_cost_usd'), denied=len(res.get('permission_denials', [])), text=res.get('result', ''))
base = read(sys.argv[1]); total = big = 0
print('起動の分', base['size'], base['model'], base['end'])
for p in sys.argv[2:]:
    r = read(p); net = r['size'] - base['size']; total += net; big = max(big, net)
    print(p.split('/')[-1], '起動の分を除くトークン', net, {k: v for k, v in r.items() if k != 'text'})
print('合計', total, '次を動かすと超えるおそれ' if total + big > 200000 else '続けてよい')
```

道具は読み取りの3つだけ。`--safe-mode` は、Mac の CLAUDE.md、Skill、hook、プラグイン、MCP を読まずに始める指定。フラグがないと言われたら、`claude --version` を添えて報告し、外して続けない。

はじめに起動の分を測る。

```bash
WORK=ここに控えたパス
echo 'OK とだけ返してください。' > "$WORK/ask-base.txt"
bash "$WORK/run.sh" "$WORK/626" "$WORK/ask-base.txt" "$WORK/out-base.jsonl"
python3 "$WORK/usage.py" "$WORK/out-base.jsonl"
```

`model` が Sonnet、`error` が `False` で、起動の分が 0 でなければ、1回ずつ順に動かす。数分かかることがあるので、バックグラウンドで動かして終わりを待つ。`error` が `True` の回（ログインしていない、利用の上限など）は、止めて報告する。

```bash
WORK=ここに控えたパス
bash "$WORK/run.sh" "$WORK/626" "$WORK/ask-626-failure.txt" "$WORK/out-1-626-failure.jsonl"
python3 "$WORK/usage.py" "$WORK/out-base.jsonl" "$WORK"/out-[1-4]-*.jsonl
```

残りは `out-2-139-contract.jsonl`、`out-3-301-failure.jsonl`、`out-4-301-contract.jsonl` に、それぞれの `ask-*.txt` で動かす（作業するフォルダも PR に合わせる）。毎回そのあとに `usage.py` を動かし、「次を動かすと超えるおそれ」と出たら、残りを動かさずに報告する。

数え方:

- **起動の分を除くトークン**は、最後のやり取りに入ったトークンと出力の合計から、起動の分を引いた数。前の比較とほぼ同じ数え方で、20万の上限はこの数で見る。
- `all_input` は、やり取りごとの入力を全部足した数で、キャッシュから読んだ分も毎回入る。前の比較の数とは比べられないので、分けて報告する。
- `usd` は API の値段で計算した目安。1回0.50ドルで止まる。`end` が `error_max_budget_usd` なら、その回は「途中で止まった」と書き、やり直さない。

### 前の比較と違うところ

| 項目 | 前（Opus） | 今回 |
| --- | --- | --- |
| モデル | claude-opus-5-6 | Sonnet（`usage.py` の `model` に出る名前） |
| 動かし方 | Claude Code のサブエージェント | `claude -p` |
| 使える道具 | サブエージェントに付いているもの | Read、Grep、Glob だけ |
| 起動の分 | 約6.8万 | 測った数 |
| 置き場所 | 別のパス | `$WORK` のパス |

渡す文と、func.diff、pr.md、failure.md、contract.md の中身は同じ。文には pr.md を読むようにとは書いていない。これも前と同じなので、直さない。

## 5. 付いてきたテストを動かす

4回が終わってから行う。先に `src` に置くと、あとの回の Sonnet に見えてしまう。

結果の文を取り出す。

```bash
WORK=ここに控えたパス
cd "$WORK" && python3 -c "
import sys; sys.argv=['x','out-base.jsonl']; exec(open('usage.py').read())
import glob
for p in sorted(glob.glob('out-[1-4]-*.jsonl')): print('=====', p); print(read(p)['text'])"
```

返事が JSON の配列だけでなくても、中の配列を読めばよい。形が違ったことは報告に書く。

指摘ごとに、`test` が空でなければ次のように動かす。

1. テストの中身を読む。`src` の外のファイル、ネットワーク、クラスタ、ほかのプロセスに触るものは動かさず、「動かしていない」にする。
2. 1行目のコメントの場所（`$WORK/<PR>/src` の中）に置く。同じ名前のファイルがあれば、上書きせずに `zz_trial_test.go` にする。
3. そのテストだけを動かす。

   ```bash
   cd "$WORK/626/src" && go test -count=1 -timeout 60s -run '^テスト名$' ./パッケージのパス
   ```

4. 結果を分けたら、置いたファイルを消してから次に進む。

| 分け方 | 条件 |
| --- | --- |
| 再現 | テストが落ち、落ちた理由が指摘の `result` と同じ |
| 通る | テストが通る |
| コンパイルできない | そのままではビルドできない。直さずに、エラーの1行を書く |
| 理由が違う | 落ちたが、偽物の作り方やテストの期待が誤っている |
| Mac では動かない | Linux だけのコードかテスト、eBPF、root、dlv が要るもの |
| 動かしていない | `test` が空か、1 に当たる |

GOOS の違い: 3本の PR が変えたパッケージのテストは、`internal/adapter/tracer/ebpf/uprobe` を除いて、`GOOS=darwin GOARCH=arm64` でビルドできることを確かめてある。`uprobe` のテストは Linux だけなので、「Mac では動かない」にする。`go test` に `GOOS=linux` を付けても Mac では実行できない。

## 6. 報告と片付け

指摘が正しいかの採点はしない。次の3つを、最後のメッセージに全部書く。ファイルには残さない。

1. 数の表

   | 順 | PR と視点 | 起動の分を除くトークン | all_input | 出力 | 道具を使った回数 | やり取りの回数 | usd | 終わり方 |
   | --- | --- | --- | --- | --- | --- | --- | --- | --- |

   表の下に、起動の分のトークン、モデルの名前、トークンの合計を書く。

2. 指摘の一覧。PR と視点ごとに、Sonnet が返した順に全部書く。
   - Sonnet の `file`、`when`、`result`、`evidence` の文を、直したり縮めたりせずにそのまま
   - テストの結果の分け方（手順5の表の言葉）と、テストの名前。落ちたときとビルドできなかったときは、理由の分かる出力の行。`test` が空なら、`why_no_test` の文をそのまま
   - 指摘がなかった回は「指摘なし」

3. 気づいたこと。shasum が違ったファイル、JSON の形でなかった返事、途中で止まった回、手順どおりにできなかったこと。なければ「なし」

最後のメッセージを書く前に、一時フォルダを消す。書くことは先に控えておく。`echo "$WORK"` と `ls "$WORK"` で中身を確かめ、変数ではなく、出てきたパスをそのまま書いて `rm -r` する。Go のモジュールのキャッシュは消さない。リポジトリで `git status` を見て、始める前と同じかを確かめる。最後のメッセージに、Mac のユーザー名が入ったパスは書かない。
