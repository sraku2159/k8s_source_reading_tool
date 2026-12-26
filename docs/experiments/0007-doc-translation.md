# 0007 英語のドキュメントの翻訳

- 関係する Issue: #8
- 状態: 実機で試した。Claude Code の非対話モード（`claude -p`）と、オフラインの翻訳モデル（Argos Translate）で、v1.36.0 の説明文をすべて訳した。用語のぶれが見つかった Sonnet の 21 件は、用語集を足して訳し直した。Claude の Messages API、DeepL、Google Cloud Translation は API キーがないので未実施で、キーなしで確かめられることだけを確かめた。どの案も要件を完全には満たさなかったので相談し、フェーズ1では訳さないことにした（2026-12-07、[選んだ案](#選んだ案)）。
- 試した環境: 下調べはソースの読解と公式のドキュメントで行った（2026-12-06）。Kubernetes の参照先は v1.36.0（コミット `ecf6decece6a6de25a57aad9ba90b6ce580f6f78`）。kubernetes/website は main（コミット `ee8a16e`）と、v1.36 のドキュメントのサイト（v1-36.docs.kubernetes.io）を見た。
  - 実機での試行（2026-12-06）: `--help` は OrbStack のマシン `kaidoku-exp`（Ubuntu、arm64）にある、v1.36.0 からビルドしたバイナリから取った。翻訳と計測は Mac（Apple M4 Pro、12 コア、メモリ 24 GB、macOS 27.2）で行った。
  - `claude -p`: Claude Code 2.1.332、Max プランのサブスクリプションのログイン。モデルは `claude-haiku-5-5`（`--model haiku`）と `claude-sonnet-5-5`（`--model sonnet`）。effort はデフォルトのまま。
  - Argos Translate 1.11.0（CTranslate2 4.9.2）、英日のモデル translate-en_ja 1.1、Python 3.12、CPU で実行。
  - 試したコードと手順は [experiments/doc-translation](../../experiments/doc-translation/README.md) に置いた（Go 1.27.4 の独立したモジュール）。
- 下調べに使った資料: Kubernetes v1.36.0 のソース、kubernetes/website の生成済みリファレンスと日本語のページ、Claude、DeepL、Google Cloud Translation の公式のドキュメントと料金のページ、Claude Code の公式のドキュメント（各案の出典としてこの文書に載せたリンク）

## 確かめること

要件の「[実装の前に確かめること](../requirements.md#実装の前に確かめること)」の「英語のドキュメントの翻訳」を確かめる。要件の「[クラスタの起動と設定](../requirements.md#クラスタの起動と設定)」にある、設定値の説明を参照先の公式ドキュメントと同期させ、日本語のドキュメントが古いか英語しかないときは英語を日本語に訳して表示する機能を、どの方法で実現するかを決める。受入条件は「[クラスタの起動と設定の受入条件](../requirements.md#クラスタの起動と設定の受入条件)」の設定値の一覧の行で、「ドキュメントと一致」は参照先からビルドしたバイナリの `--help` の説明文（日本語ではその翻訳）と一致することを指す。

## 比べる基準

- 要件を満たすか: 「[受入条件で使う言葉](../requirements.md#受入条件で使う言葉)」のとおり、日本語の説明が、参照先からビルドしたバイナリの `--help` の説明文の翻訳と一致すること。フラグ名、値、コードなどを原文のまま残し、同じ英語の用語を同じ日本語に訳すこと。
- 計測した値: 1つの参照先を訳しきるまでの時間、課金の単位で数えた量（文字数またはトークン数）と費用、訳さずに残す語が崩れた数、用語のぶれの数、人の目で見た訳の質。
- 実装と保守の手間: 認証情報の用意、用語集の置き場所、API の変更やプランの変更への追従。

## 下調べで分かったこと

### 設定値の説明の定義と --help での表示

- 説明文は、各コンポーネントの options のコードで、pflag の `fs.XxxVar(&値, "フラグ名", デフォルト値, "説明")` の最後の引数として定義されている。例: `--advertise-address` は [server_run_options.go#L335](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/apiserver/pkg/server/options/server_run_options.go?plain=1#L335)。
- 説明文の多くは実行時に組み立てられる。`--enable-admission-plugins` は登録済みのプラグインの一覧を連結し（[admission.go#L108](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/apiserver/pkg/server/options/admission.go?plain=1#L108)）、kube-controller-manager の `--controllers` は `fmt.Sprintf` でコントローラーの一覧を埋め込む（[generic.go#L65](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/controller-manager/options/generic.go?plain=1#L65)）。フラグ名も `fmt.Sprintf("audit-%s-mode", pluginName)` のように組み立てるものがある（[audit.go#L362](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/apiserver/pkg/server/options/audit.go?plain=1#L362)）。
- フラグはセクションごとに `NamedFlagSets` にまとめられる（[sectioned.go#L34](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/component-base/cli/flag/sectioned.go?plain=1#L34)）。kube-apiserver では [options.go#L143](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/controlplane/apiserver/options/options.go?plain=1#L143) から generic、etcd、secure serving などのセクションに分けて登録する。
- 3つのコンポーネントは、どれも `term.TerminalSize` で出力先の幅を取り、`cliflag.SetUsageAndHelpFunc` に渡す（[kube-apiserver の server.go#L141](https://github.com/kubernetes/kubernetes/blob/v1.36.0/cmd/kube-apiserver/app/server.go?plain=1#L141)、[kube-controller-manager の controllermanager.go#L183](https://github.com/kubernetes/kubernetes/blob/v1.36.0/cmd/kube-controller-manager/app/controllermanager.go?plain=1#L183)、[kube-scheduler の server.go#L131](https://github.com/kubernetes/kubernetes/blob/v1.36.0/cmd/kube-scheduler/app/server.go?plain=1#L131)）。
- `--help` は `cmd.Long` と使い方の行を出したあと、セクションごとに `<名前> flags:` の見出しとフラグの一覧を出す（[sectioned.go#L95](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/component-base/cli/flag/sectioned.go?plain=1#L95)、[sectioned.go#L63](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/component-base/cli/flag/sectioned.go?plain=1#L63)）。
- 出力先が端末でないとき、`TerminalSize` はエラーと幅 0 を返す（[term.go#L29](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/component-base/term/term.go?plain=1#L29)）。幅が 0 なら pflag は折り返さず、説明文の中の改行のあとに字下げだけを入れる（[pflag の flag.go#L656](https://github.com/kubernetes/kubernetes/blob/v1.36.0/vendor/github.com/spf13/pflag/flag.go?plain=1#L656)）。パイプやファイルに出した `--help` は、端末の幅に左右されずに毎回同じ形になる。
- 1つのフラグの行は pflag の `FlagUsagesWrapped` が作る（[flag.go#L705](https://github.com/kubernetes/kubernetes/blob/v1.36.0/vendor/github.com/spf13/pflag/flag.go?plain=1#L705)）。行の形は `      --名前 型 説明 (default 値) (DEPRECATED: 理由)` で、デフォルト値がゼロ値でないときだけ `(default …)` を付け足し（[flag.go#L752](https://github.com/kubernetes/kubernetes/blob/v1.36.0/vendor/github.com/spf13/pflag/flag.go?plain=1#L752)）、`Deprecated` があれば `(DEPRECATED: …)` を付け足す（[flag.go#L759](https://github.com/kubernetes/kubernetes/blob/v1.36.0/vendor/github.com/spf13/pflag/flag.go?plain=1#L759)）。説明文の中にバッククォートで囲んだ語があれば、`UnquoteUsage` がバッククォートを外し、その語を型の名前の位置に出す（[flag.go#L592](https://github.com/kubernetes/kubernetes/blob/v1.36.0/vendor/github.com/spf13/pflag/flag.go?plain=1#L592)）。
- `Hidden` のフラグは一覧から外れる（[flag.go#L712](https://github.com/kubernetes/kubernetes/blob/v1.36.0/vendor/github.com/spf13/pflag/flag.go?plain=1#L712)）。`MarkDeprecated` は `Hidden` も立てる（[flag.go#L432](https://github.com/kubernetes/kubernetes/blob/v1.36.0/vendor/github.com/spf13/pflag/flag.go?plain=1#L432)）。
  - 下調べでは、`MarkDeprecated` された kube-apiserver の `--admission-control` も一覧から外れると見ていたが、実機の `--help` には `(DEPRECATED: …)` 付きで出た。`MarkDeprecated` の直後に `Hidden = false` に戻しているためである（[admission.go#L83-L84](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/kubeapiserver/options/admission.go?plain=1#L83-L84)）。v1.36.0 の3つのコンポーネントで、`(DEPRECATED: …)` 付きで出たのは kube-apiserver の `--admission-control` と `--enable-logs-handler` の2つだった。
  - kube-scheduler の `Deprecated flags:` のセクションのフラグ（`--kubeconfig` など）は、pflag の非推奨ではなく、説明文の先頭に `DEPRECATED:` と書かれているだけで、一覧に出る。
  - `Hidden` のまま一覧から外れるフラグ（kube-apiserver の `--kubelet-port` など。[options.go#L134](https://github.com/kubernetes/kubernetes/blob/v1.36.0/cmd/kube-apiserver/app/options/options.go?plain=1#L134)。実機の `--help` にも出なかった）は、「ドキュメントと一致」の基準になる説明文を `--help` から取れない。設定値の一覧でどう扱うか（一覧から外すか、ソースの説明を英語のまま出すか）は、実装の前に決める必要がある。
- kubernetes/website の英語のリファレンス（`content/en/docs/reference/command-line-tools-reference/kube-apiserver.md` など）は、[reference-docs](https://github.com/kubernetes-sigs/reference-docs/) の生成器がソースから作ったもので、ページの先頭にそう書かれている。この生成器は `--admission-control` も載せるので、`--help` とは載せるフラグの範囲が違う。

### 設定値の数と説明文の量

数え方は2つ試した。

1つ目はソースの grep。次のコマンドで、pflag の登録の呼び出しの中からフラグ名の文字列を拾い、重複を除いて数えた。

```sh
grep -rhoE --include='*.go' --exclude='*_test.go' \
  '\.(Bool|String|Int|Int32|Int64|Uint|Uint32|Uint64|Float32|Float64|Duration|IP|IPNet|IPSlice|StringSlice|StringArray|StringToString|IntSlice|Var)(Var)?P?\([^"]{0,120}"[a-z0-9][a-z0-9.-]*"' <ディレクトリ> \
  | grep -oE '"[a-z0-9][a-z0-9.-]*"$' | tr -d '"' | sort -u | wc -l
```

対象のディレクトリは、各コンポーネントの `cmd/<名前>/app/options` に、共通の `staging/src/k8s.io/apiserver/pkg/server/options`、`staging/src/k8s.io/component-base` の logs、compatibility、cli、version/verflag、metrics を足したもの（kube-apiserver は `pkg/controlplane/apiserver/options` と `pkg/kubeapiserver/options` も、kube-controller-manager は `staging/src/k8s.io/controller-manager/options` と `staging/src/k8s.io/cloud-provider/options` も足した）。

2つ目は生成済みの英語のリファレンスで、kubernetes/website の main（v1.37 相当）のページの表の行を数え、説明の文字数（HTML のタグを除く）も数えた。

| コンポーネント | grep で拾った名前 | うちリファレンスにもある名前 | リファレンスのフラグ数 | リファレンスの説明の文字数 |
| --- | --- | --- | --- | --- |
| kube-apiserver | 154 | 129 | 170 | 34,225 |
| kube-controller-manager | 219 | 137 | 146 | 25,389 |
| kube-scheduler | 122 | 55 | 60 | 11,319 |

- grep の数は目安にとどまる。`fmt.Sprintf` や定数で組み立てる名前（audit の `audit-%s-*`、`oidcIssuerURLFlag` などの定数）を拾えず、共通のディレクトリにあってそのコンポーネントが使わない option のフラグを拾い過ぎるため。正確な数は、ビルドしたバイナリの `--help` を解析して数える。
- 説明文の量は、3つのコンポーネントの合計で約 71,000 文字。共通のフラグ（TLS、認証、ログなど）を重ねて数えないと、異なる説明文は 279 件、約 51,600 文字になる。
- `--feature-gates` の説明は、末尾の `Options are:` 以降に feature gate の一覧（約 11,000 文字）を含む。この一覧は機械的に作られた `名前=true|false (段階 - default=値)` の並びなので、訳す対象から外して上の数にも含めていない。
- v1.36.0 の数は、実機の `--help` から数え直した。結果は[実機の --help から取り出した説明文](#実機の---help-から取り出した説明文)に書く。

### feature gate の説明の出どころ

- `--feature-gates` の説明文のうち、各 feature gate について出るのは `名前=true|false (段階 - default=値)` だけである（[feature_gate.go#L109](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/component-base/featuregate/feature_gate.go?plain=1#L109)）。GA、Deprecated、PreAlpha のものは一覧から外れる（[feature_gate.go#L1009](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/component-base/featuregate/feature_gate.go?plain=1#L1009)）。一覧は compatibility のレジストリで `kube:` などのコンポーネント名を付けて並べる（[registry.go#L264](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/component-base/compatibility/registry.go?plain=1#L264)）。
- 各 feature gate の意味の説明は、`pkg/features/kube_features.go` の定数の上の Go のコメントに書かれている（[kube_features.go#L31](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/features/kube_features.go?plain=1#L31) のテンプレートと、[#L42](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/features/kube_features.go?plain=1#L42) からの例）。もう1つの出どころは kubernetes/website の feature gate のページである。
- 要件で feature gate について表示するのは、有効かどうか、デフォルト値、段階で、これらは `--help` の一覧と `VersionedSpecs` から取れる。要件に挙がっているのはこの3つなので、この実験では `--feature-gates` フラグそのものの説明文だけを訳す対象にする。

### 日本語のドキュメントの状況

- kubernetes.io の日本語の「コマンドラインツールのリファレンス」では、kube-apiserver、kube-controller-manager、kube-scheduler、kubelet、kube-proxy のページは英語のページ（`(EN)` のマーク）を表示する。日本語で書かれているのはフィーチャーゲートと Kubelet 認証/認可のページだけである（[日本語の一覧](https://kubernetes.io/ja/docs/reference/command-line-tools-reference/)、[v1.36 の日本語の一覧](https://v1-36.docs.kubernetes.io/ja/docs/reference/command-line-tools-reference/)。どちらも 2026-12-06 に確認）。
- 日本語のフィーチャーゲートのページは1枚の表の形で、表に出てくるバージョンは 1.27 が一番新しい（[日本語のフィーチャーゲート](https://kubernetes.io/ja/docs/reference/command-line-tools-reference/feature-gates/)）。v1.36 の内容とは合わない。
- 結論として、v1.36.0 を参照先にすると、コントロールプレーンの4つのコンポーネントの説明はすべて英語から訳すことになる。

## 説明文の取り出し方

候補は3つある。

- `--help` の出力を解析する（第一候補）。受入条件の定義が `--help` の説明文なので、取り出したものがそのまま基準になる。解析の決まりは次のとおり。
  - 出力をパイプかファイルに向けて、折り返しのない形にする（[term.go#L29](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/component-base/term/term.go?plain=1#L29)）。
  - `<名前> flags:` の行でセクションを切り替える。
  - 2文字または6文字の空白に続けて `-x, --名前` または `--名前` で始まる行を、新しいフラグの始まりとする。それより深く字下げされた行は、直前のフラグの説明文の続き（説明文の中の改行）として連結する。
  - 末尾の `(DEPRECATED: …)` と `(default …)` は pflag が付け足したものなので、末尾から順に外して、デフォルト値の項目に移す。実機の出力で、外したデフォルト値 177 件に空白や括弧を含むものはなく、説明文の途中に残った `(default` は7件だった。`(default:1.36)` の形の6件（3つのコンポーネントの `--emulated-version` と `--min-compatibility-version`）と、kube-apiserver の `--storage-backend` の "Options: 'etcd3' (default)." で、どれも末尾の `(default …)` とは形が違うので、説明文として残る。
  - 説明文の開始の列は、セクションの中で最も長い「名前と型」の長さに3を足した位置になり、説明文の中の改行のあとも同じ列まで字下げされる（[flag.go#L770](https://github.com/kubernetes/kubernetes/blob/v1.36.0/vendor/github.com/spf13/pflag/flag.go?plain=1#L770)）。字下げの幅で判定するより、この列で切るほうが、説明文の中の空行や行頭の空白を崩さない。実装は [helpparse](../../experiments/doc-translation/helpparse/helpparse.go)。
- ソースから取り出す。説明文の多くは実行時に連結や `fmt.Sprintf` で作られるので、Go の構文木から文字列を取り出しても `--help` と一致しない。そのため、この方法は候補から外す。
- 参照先のコマンド（`app.NewAPIServerCommand()` など）を呼び出し、`cmd.Flags().VisitAll` で `Usage`、`DefValue`、`Deprecated`、`Hidden` を JSON に出す小さな Go のプログラムを、Kubernetes のリポジトリの外に置いてビルドする。解析のエラーがなく、`Hidden` のフラグの説明も取れる。代わりに、参照先ごとにこのプログラムを Kubernetes の go.mod に合わせてビルドする手間がかかる。`--help` の解析で困ったときの予備の案にする。

## 実機の --help から取り出した説明文

[説明文の取り出し方](#説明文の取り出し方)の決まりで、v1.36.0 の3つのコンポーネントの `--help` を解析した。出力は [testdata/help](../../experiments/doc-translation/testdata/help/) に保存し、[scripts/fetch-help.sh](../../experiments/doc-translation/scripts/fetch-help.sh) で取り直すと同じ内容になることを確かめた。

| コンポーネント | フラグ数 | `(DEPRECATED: …)` 付き | 説明文の文字数 |
| --- | --- | --- | --- |
| kube-apiserver | 172 | 2 | 44,881 |
| kube-controller-manager | 148 | 0 | 36,034 |
| kube-scheduler | 62 | 0 | 21,728 |

- フラグ数は、下調べで数えた生成済みリファレンス（v1.37 相当の main）の 170、146、60 に、それぞれ 2 を足した数になった。`--help` には `-h, --help` と `--version` の2つの `Global flags` が加わるので、数は合う。
- 説明文が空のフラグはなかった。
- 同じ説明文を1つにまとめると、382 個のフラグが 282 件の「訳す単位」になった。約 26% の重なりがある。
- `--feature-gates` の説明文の末尾の一覧（`Options are:` の改行から後ろ）を訳す対象から外し、原文のままつなぎ直す。外した一覧は 19,539 文字で、訳す文字数は 282 件で 52,971 文字になった。下調べの見積もり（279 件、約 51,600 文字）とほぼ同じ。
- 訳す 282 件から、原文のまま残す語を 581 個取り出した。規則は [verbatim.go](../../experiments/doc-translation/verbatim/verbatim.go) にあり、`--` で始まるフラグ名、URL、パス、引用符で囲んだ値、`key=value` や `host:port` の形の値、点でつないだ識別子（`authentication.k8s.io`）、単位付きの値（`1m0s`）、数、大文字の略語（`TLS`、`SO_REUSEADDR`）、CamelCase の識別子、識別子のカンマ区切りの一覧（admission のプラグインやコントローラーの一覧）を拾う。
- 崩れの確かめは、訳文にも同じ規則を当てて語を取り出し、原文の語が原文の回数以上あるかを比べる（[verbatim.go](../../experiments/doc-translation/verbatim/verbatim.go) の `Missing`）。訳文では日本語の文字と隣り合うので、URL とパスの規則は日本語の文字の前後でも切れるようにした（原文は ASCII だけなので、原文から取り出す語は変わらない）。
- 確かめが語を見逃さないことは、v1.36.0 の 282 件のすべてで、取り出した 581 語を1つずつ消した訳文を作り、消した語が必ず報告されることで確かめた（[check_test.go](../../experiments/doc-translation/check/check_test.go) の `TestDropEachTokenOnRealHelp`）。最初の実装は訳文を部分文字列で数えていたため、"10" の中の "1" のように、581 語のうち 17 語を消しても見逃した。誤検出がないことは、訳文が原文と同じなら何も報告しないことで確かめた（同じファイルの `TestIdentityOnRealHelp`）。

## 日本語のドキュメントが参照先と同じバージョンかの判定

1. 参照先のバージョンを決める。参照先のコミットで `git describe --tags` を実行し、`v1.X.Y` から `1.X` を取る。タグからずれたコミットやブランチも、いったん直近のタグの `1.X` を使う。
2. kubernetes/website のブランチを決める。website の main は現在のリリースの内容を持ち、1つ前のリリースは `release-1.X` のブランチに置かれる（[Localizing Kubernetes documentation](https://kubernetes.io/docs/contribute/localization/) の、main が v1.37、release-1.36 が1つ前と書かれた表）。`release-1.X` があればそれを、なければ main を使う。
3. そのブランチに `content/ja/docs/reference/command-line-tools-reference/<コンポーネント>.md` があるかを確かめる。今の時点では、ここで「日本語のドキュメントがない」と判定され、翻訳に進む。
4. 日本語のファイルがあれば、website の [scripts/lsync.sh](https://raw.githubusercontent.com/kubernetes/website/main/scripts/lsync.sh) と同じ考え方で、日本語のファイルを最後に変更したコミットから後に、英語のファイルに変更があるかを調べる。変更があれば日本語は古いと判定する。
5. 英語のリファレンスは生成し直しが遅れることがあるので、英語のリファレンスの表から取ったフラグ名と説明文が、参照先の `--help` から取ったものと一致するかも比べる。フラグ名の集合と説明文がすべて一致したときだけ、日本語を「参照先と同じバージョン」とみなして使う。
6. どの段階でも判定できなければ、英語から訳す側に倒す。

GitHub から website のファイルや履歴を読むには、設定で渡す GitHub のトークンを使う（[実装方針](../requirements.md#実装方針)）。

## 案に共通する進め方

### 訳す単位と訳さずに残す語

- 訳す単位はフラグ1つの説明文とする。訳す前に、次のものを原文のまま残す語として取り出す。
  - `--` で始まるフラグ名（例: `--bind-address`）。英語のリファレンスの説明文には 69 か所ある。
  - URL、ファイルのパス、`key=value` の形の値、引用符で囲んだ値、`1m0s` のような単位付きの値、ALPHA や BETA などの段階の名前。
  - CamelCase の識別子（`NodeRestriction` などのプラグイン名、`Pod` などのリソースの種類）。
  - `--feature-gates` の `Options are:` 以降、`--controllers` の `All controllers:` 以降、admission のプラグインの一覧のような、機械的に作られた一覧。これらは訳す文から切り離し、訳したあとに原文のままつなぎ直す。
- 訳したあと、取り出した語がすべて原文と同じ回数以上、訳文に語として現れるかを機械的に確かめる。崩れたものは訳し直すか、英語のまま表示してマークを付ける。

### 用語のぶれを防ぐ方法

- 英語と日本語の用語の対応表（用語集）をリポジトリに置く。最初のバージョンは kubernetes.io の日本語の[標準化用語集](https://kubernetes.io/ja/docs/reference/glossary/)から作り、Pod、Node などカタカナにせず英語のまま残す語も決める。
- 訳したあと、用語集の英語の語を含む説明文の訳に、決めた日本語が入っているかを確かめる。別の訳語（例: 「フィーチャーゲート」と「機能ゲート」）が混ざっていないかも、訳文の全体を数えて確かめる。

### 実機で使った確かめ

上の2つを、どの案の訳文にも同じように機械的に行った（[check.go](../../experiments/doc-translation/check/check.go)、[cmd/evaluate](../../experiments/doc-translation/cmd/evaluate/main.go)）。1件ごとに次の5つを確かめ、1つでも当たれば「問題あり」とする。

- 原文のまま残す語の崩れ: 訳文から同じ規則で取り出した語の中に、原文の語が原文の回数以上ない。
- 決めた訳語の欠け: 原文に用語集の英語の語があるのに、訳文に決めた訳語が1つもない。原文のまま残す語の中の語（`node-ipam-controller` の node など）は数えない。1つの説明文の中で決めた訳語が1回でも使われていれば通るので、同じ説明文の中で決めた訳語と英語が混ざるものは見つけられない（「使わない訳語」に挙げた形が混ざるものは見つけられる）。
- 使わない訳語: 訳文に、用語集で使わないと決めた訳語（「機能ゲート」「クラスタ」など）がある。
- 改行の数が原文と違う。
- 訳文に日本語の文字がない。

用語集は [glossary.tsv](../../experiments/doc-translation/glossary/glossary.tsv) で、kubernetes.io の日本語の[用語集](https://kubernetes.io/ja/docs/reference/glossary/)の見出し語（クラスター、コントローラー、フィーチャーゲート、Namespace、Pod、ノード、証明書など）に合わせた。見出し語にない語（leader election、deprecated、default、request など）は、この実験で訳語を決めた。

- 訳したときの用語集は 37 語で、指示文に埋め込んで渡した。
- 訳したあとに、次の「用語集の外のぶれの候補」で見つかった語のうち、ぶれていた 7 語を足した。signer（署名者）、job（Job）、apiserver（APIサーバー）、master（Master）、reconciler（リコンサイラー）、aggregator（アグリゲーター）、watch（Watch）で、Job、APIサーバー、Master、Watch は kubernetes.io の見出し語、残りの3つはこの実験で決めた。モデルはこの 7 語を知らずに訳したので、7 語で問題とされた件数は「決めた訳語を使ったか」ではなく、ぶれの有無を見るために使う。

用語集の外の語は、上の確かめでは見つけられない。そのため、次の方法で用語のぶれの候補を挙げた（[mixed.go](../../experiments/doc-translation/check/mixed.go)、集計の `mixedWords`）。

- 原文の英語の語（3文字以上。原文のまま残す語と、`client-ca-file` のような識別子の中の語を除く）ごとに、訳文にその語が英語のまま残った説明文と、残らなかった（訳された）説明文を数える。
- 両方がある語を候補とする。候補は読んで判定し、問題ありの件数には含めない。
- 訳された説明文どうしで訳語が違うもの（「調整」と「リコンサイラー」）は、この方法では見つけられない。用語集に足した語は、[term_usage.py](../../experiments/doc-translation/scripts/term_usage.py) で訳され方の内訳を数えて見つけた。

機械的な確かめは厳しめに作ったので、誤って問題とするもの（誤検出）がある。動詞の request を「要求する」と訳したもの、JSON Web Token のような固有の名前を英語のまま残したもの、`allocate-node-cidrs` のような設定の名前を訳さなかったものなどである。Claude の2つの訳文では、37 語の用語集で問題ありとされたものを全件読んで分類し、用語集の外のぶれの候補も読んで判定した（[review.tsv](../../experiments/doc-translation/results/review.tsv)）。判定したのは人ではなく、この実験を行ったエージェント（Claude）である。

### 同じ参照先を一度だけ訳して保存する方法

- 訳文は、英語の説明文、翻訳の方法（サービス名とモデル名）、用語集のバージョン、指示文のバージョンをまとめたもののハッシュ値をキーにして保存する。
- 参照先ごとに「フラグ名から英語の説明文のハッシュ値への対応」を保存する。表示するときは、参照先の `--help` から取った説明文のハッシュ値で訳文を引く。これで「日本語ではその翻訳と一致」を、ハッシュ値の一致として確かめられる。
- 英語の説明文が同じなら、コンポーネントや参照先が違っても同じ訳文を使い回す。3つのコンポーネントの 376 件のうち、異なる説明文は 279 件なので、最初の参照先でも約3割を節約できる（v1.36.0 の実機の `--help` では、382 件のうち 282 件）。次のバージョンの参照先では、変わった説明文だけを訳す。
- 保存先は、トレースの保存先と同じく差し替えられる形にし、最初はファイルにする。翻訳のサービスは「周辺情報の取得元」の1つとして interface の外側に置き、契約テストとフェイク実装をそろえる（[実装方針](../requirements.md#実装方針)）。

## 案: LLM の API（Claude）

- 仕組み: Messages API に、指示文、用語集、訳さずに残す語の決まりと、フラグ名と英語の説明文の組を 20 件ほどまとめて送り、フラグ名と訳文の組を JSON で受け取る。structured outputs で JSON の形を指定できる（`output_config.format`、[Structured outputs](https://platform.claude.com/docs/en/build-with-claude/structured-outputs)）。指示文と用語集は毎回同じなので prompt caching の対象にでき、Sonnet 5.5 と Haiku 5.5 では 512 トークン以上から使える（[Prompt caching](https://platform.claude.com/docs/en/build-with-claude/prompt-caching)）。急がない一括の翻訳は Batch API で 50% 安くなる（[Pricing](https://platform.claude.com/docs/en/about-claude/pricing)）。
- 要件を満たす見込み: 高い。訳さずに残す語や用語集を指示文で細かく指定でき、機械的な一覧を含む長い説明文（`--controllers` の約 1,900 文字など）も1件として扱える。出力は呼ぶたびに変わりうるので、訳したあとの機械的な確かめと、一度訳したものを保存して使い回すことで補う。
- 訳の質の確かめ方: [訳す単位と訳さずに残す語](#訳す単位と訳さずに残す語)と[用語のぶれを防ぐ方法](#用語のぶれを防ぐ方法)の確かめを全件に行う。加えて、同じ入力を2回訳して違いの出る件数を数える。人の目では、ランダムに選んだ 20 件と、長い説明文の上位5件を読む。
- 一度だけ訳して保存する方法: [同じ参照先を一度だけ訳して保存する方法](#同じ参照先を一度だけ訳して保存する方法)のとおり。キーにモデル名を含める。
- 費用の見積もり（1つの参照先、3つのコンポーネント）:
  - 前提: 訳す英語は異なる説明文の 51,600 文字。英語は 3 文字を 1 トークンと置く（料金のページには、Claude 4.7 以降のトークナイザーは同じ文章で約 30% 多くトークンを使うとある。そのため少し多めに見た）。英語は約 17,200 トークン。20 件ずつ 14 回に分け、毎回の指示文と用語集を 3,000 トークンと置くと、入力は約 60,000 トークン。出力は日本語と JSON で入力の英語の 1.5 倍強と置き、約 30,000 トークン。
  - 単価（[Pricing](https://platform.claude.com/docs/en/about-claude/pricing)、2026-12-06 に確認、100 万トークンあたり）: Haiku 5.5 は入力 $0.10、出力 $0.50（1回のプロンプトが 10 万トークン以下のとき）。Sonnet 5.5 は入力 $2、出力 $10。Opus 5.5 は入力 $4、出力 $20。
  - 計算: Haiku 5.5 は 0.06 × $0.10 + 0.03 × $0.50 ≒ $0.02。Sonnet 5.5 は 0.06 × $2 + 0.03 × $10 ≒ $0.42。Opus 5.5 は 0.06 × $4 + 0.03 × $20 ≒ $0.84。Batch API を使うとそれぞれ半分になる。トークン数の置き方が 3 倍ずれても、1つの参照先で数ドルに収まる。
- 実機で試す手順:
  1. OrbStack の Linux マシンで v1.36.0 の kube-apiserver、kube-controller-manager、kube-scheduler をビルドし、それぞれ `<バイナリ> --help > help.txt` で説明文を取り出す。
  2. [説明文の取り出し方](#説明文の取り出し方)の決まりで解析し、フラグ数、異なる説明文の数、文字数を記録する。
  3. 用語集の最初のバージョンを作る。
  4. API キーを設定で渡し、Haiku 5.5 と Sonnet 5.5 で異なる説明文をすべて訳す。
  5. 訳さずに残す語と用語の確かめ、2回訳したときの違い、人の目での確認を行う。
  6. 参照先を v1.37.0 に変えて同じことを行い、保存した訳文を使い回せた割合を記録する。
- 計測する値: 全件を訳すまでの時間、リクエストの数、API の応答の `usage` の入力と出力のトークン数と、そこから計算した費用、訳さずに残す語が崩れた件数、用語のぶれの件数、2回訳して違いの出た件数、人の目での評価（20 件と長い5件のうち、直す必要があった件数）、v1.37.0 で訳文を使い回せた割合。
- 試した内容: API キーがないので、Messages API そのものは未実施。同じモデル（Haiku 5.5、Sonnet 5.5）を、次の[案: Claude Code の非対話モード（claude -p）](#案-claude-code-の非対話モードclaude--p)で呼んで訳した。指示文、用語集、入力の形、出力の JSON の形は、この案でもそのまま使える。
- 結果: 同じモデルに同じ指示文と入力を渡すので、訳の質は次の案の結果と同じと見ている（推測。Messages API では試していない）。違うのは、呼び出しの仕組み（structured outputs を `output_config.format` で指定する）、Claude Code が足す文脈がないこと、API キーで認証して従量課金になることである。
- 計測した値: 未実施。費用は、次の案の `total_cost_usd`（Claude Code が一覧の単価で計算した見積もり）が、この案で払う額の目安になる。Sonnet で 1つの参照先あたり約 $0.57、Haiku で約 $0.08。

## 案: Claude Code の非対話モード（claude -p）

- 仕組み: Claude Code を非対話モード（`claude -p`）で呼び、指示文でデフォルトのシステムプロンプトを置き換え、`--output-format json --json-schema` で `{"translations": [{"id", "ja"}]}` の形の JSON を `structured_output` に受け取る（[Run Claude Code programmatically](https://code.claude.com/docs/en/headless) の「Get structured output」）。認証はサブスクリプションのログインで、API キーは要らない。説明文は英語の文字数で 6,000 文字か 25 件ごとにまとめ、1回の呼び出しに渡した。12 回の呼び出しを、同時に3つずつ動かした。実装は [claudecli.go](../../experiments/doc-translation/claudecli/claudecli.go) と [cmd/claudetranslate](../../experiments/doc-translation/cmd/claudetranslate/main.go)、指示文は [prompt/system.md](../../experiments/doc-translation/prompt/system.md)。
- 隔離: `--bare` はサブスクリプションのログインを読まない（同じページの「Start faster with bare mode」に "In bare mode, Claude Code never reads OAuth credentials or the system keychain" とある）ので使えない。代わりに、利用者の設定、CLAUDE.md、hooks、MCP、ツールが訳文に入らないよう、次のようにした。フラグの意味は [CLI reference](https://code.claude.com/docs/en/cli-reference)、環境変数は [Environment variables](https://code.claude.com/docs/en/env-vars)、`--settings` に渡した3つの設定は [Settings reference](https://code.claude.com/docs/en/settings-reference) による（`disableAllHooks` は hooks などをまとめて止め、`syncClaudeAiPlugins` と `syncClaudeAiSkills` を false にすると claude.ai のアカウントで有効にしたプラグインとスキルを読まない）。`--setting-sources` は、CLI reference には読み込む設定の元を `user`、`project`、`local` のカンマ区切りで指定するとだけあり、空にしたときの動きは書かれていない。空にするとどの設定ファイルも読まないことは、下の確かめで実機の結果から判断した。

  | 手段 | 防ぐもの |
  | --- | --- |
  | リポジトリの外の空の一時ディレクトリで動かす | 作業ディレクトリの CLAUDE.md と `.claude/` |
  | 環境変数 `CLAUDE_CODE_DISABLE_CLAUDE_MDS=1` | user、project、auto memory の CLAUDE.md |
  | 環境変数 `CLAUDE_CODE_DISABLE_AUTO_MEMORY=1` | auto memory |
  | `--setting-sources ""` | user、project、local の設定ファイル。利用者の設定にある `language` や hooks、プラグインの有効化が入らない（公式のドキュメントではなく、実機の結果による） |
  | `--settings '{"disableAllHooks":true,"syncClaudeAiPlugins":false,"syncClaudeAiSkills":false}'` | hooks と、claude.ai から同期するプラグインとスキル |
  | `--system-prompt-file` | デフォルトのシステムプロンプト（翻訳の指示文に置き換える） |
  | `--tools ""` | 組み込みのツール。`--json-schema` が使う StructuredOutput ツールだけが残る |
  | `--strict-mcp-config`（`--mcp-config` は渡さない） | MCP サーバー |
  | `--disable-slash-commands`、`--no-session-persistence` | スキルとコマンド、セッションの保存 |

- 隔離の確かめ方（記録は [results/isolation](../../experiments/doc-translation/results/isolation/README.md)。アカウントの情報などを除いて保存した）:
  - `--output-format stream-json --verbose` の最初の `system/init` のイベントで、`tools`、`mcp_servers`、`skills`、`slash_commands` を見た。訳すときと同じ設定（`--json-schema` あり）では、`tools` が `["StructuredOutput"]` だけで、ほかは空だった。プラグインは、`--setting-sources user` では 14 個（うち Claude Code に組み込みの `cc-plugin-*` が4つ）が読まれ、`--setting-sources ""` では組み込みの4つだけになった。
  - 同じ短い指示（"Say hello in one short sentence."）で、入力のトークン数（`input_tokens`、`cache_creation_input_tokens`、`cache_read_input_tokens` の合計）と返事を比べた。この確かめは `--tools "" --disallowedTools "*"` を付け、`--json-schema` を付けずに行ったので、訳すときの設定とは少し違う。

    | 設定 | 入力のトークン数 | 返事 | 生の出力 |
    | --- | --- | --- | --- |
    | `--setting-sources user`、CLAUDE.md を止めない | 1,498 | 日本語 | results/ に記録なし（実行したときの画面の出力のみ） |
    | `--setting-sources user`、`CLAUDE_CODE_DISABLE_CLAUDE_MDS=1` | 804 | 日本語 | あり |
    | `--setting-sources ""`、CLAUDE.md を止めない | 655 | 英語 | results/ に記録なし（実行したときの画面の出力のみ） |
    | `--setting-sources ""`、`CLAUDE_CODE_DISABLE_CLAUDE_MDS=1`（採用） | 655 | 英語 | あり |

    `~/.claude/CLAUDE.md` を読むと約 700 トークン増え、利用者の設定（`language`）を読むと、英語で聞いても日本語で答えた。採用した設定では、どちらも入らなかった。`--setting-sources ""` だけでも CLAUDE.md は読まれなかったが、念のため環境変数も残した。
  - 採用した設定で、モデルに「呼べるツールと、システムプロンプトのほかに受け取った文脈」を尋ねると、ツールはなく、文脈は作業ディレクトリや OS などの環境の情報と、利用者のアカウントの情報だけだと答えた（入力は 716 トークン）。上の表の 655 トークンのうち、指示文と問いを除いた大部分は Claude Code が足すもので、フラグでは外せなかった。訳文に影響する内容ではない。
  - `--disallowedTools "*"` も試したが、StructuredOutput ツールまで外れ、`structured_output` が返らなかった（モデルは結果を文章で返した。この出力は results/ に記録なし）。そのため使わない。
  - 公式に文書化された `--safe-mode`（[Debug your configuration](https://code.claude.com/docs/en/debug-your-config) の「Test against a clean configuration」。CLAUDE.md、スキル、プラグイン、hooks、MCP サーバー、auto memory などを止める）とは比べていない。実験のときに見落としていた。`--safe-mode` は設定の不具合を調べるためのモードで、組み込みのツールは止めないので、使うとしても `--tools ""` などと組み合わせることになる。[選んだ案](#選んだ案)では本番のデフォルトの候補を `claude -p` にしないので、比べるのは `claude -p` を使うと決めたときにする。
- 試した内容:
  1. 282 件（52,971 文字）を Haiku と Sonnet でそれぞれ1回ずつ訳した。
  2. ランダムに選んだ 20 件（[review-sample-ids.txt](../../experiments/doc-translation/results/review-sample-ids.txt)）を、それぞれのモデルでもう1回訳し、1回目と比べた。
  3. 全件に[実機で使った確かめ](#実機で使った確かめ)を行い、問題ありとされたものを全件読んで分類した。
  4. 20 件と、長い順の5件（1件が重なり、計 24 件）を読んで、直す必要があるかを判定した。判定したのは人ではなく、この実験を行ったエージェント（Claude）である。
  5. 用語集の外のぶれの候補を挙げて読み、ぶれていた語を用語集に足して数え直した（[実機で使った確かめ](#実機で使った確かめ)）。
  6. Sonnet でぶれた4語（signer、master、reconciler、aggregator）を含む 21 件（3,998 文字）だけを、44 語の用語集を入れた指示文で Sonnet に訳し直し、全件の訳文に差し替えて確かめた（[claude-sonnet-glossary44](../../experiments/doc-translation/results/claude-sonnet-glossary44/run.json)）。Haiku の5語のうち、aggregator と reconciler はこの4語に入る。Haiku は訳し直していない。
- 入力の違いと再現性:
  - 原文のまま残す語の規則と用語集は、訳文の誤検出を見ながら途中で直した（点でつないだ識別子を足す、証明書の訳語に「認証局」を足す、大文字の略語に `_` を含める、複数形の s を語に含めない）。原文のまま残す語は、説明文ごとに一覧にして入力の `keep` として渡す（以下、keep と書く）。用語集は指示文に埋め込むので、keep の一覧だけでなく指示文も実行ごとに違う。確かめと集計は、どの案も最後の規則で行った。

    | 実行 | keep の規則 | 指示文の用語集 | 最後の規則と keep が違う件数 |
    | --- | --- | --- | --- |
    | Haiku の全件 | 直す前 | 37 語。証明書の訳語は「証明書」だけ | 282 件のうち 33 件 |
    | Sonnet の全件 | 最初の2つを直したあと | 37 語。証明書の訳語は「証明書」または「認証局」 | 282 件のうち 18 件 |
    | Haiku と Sonnet の 20 件の訳し直し | Sonnet の全件と同じ | Sonnet の全件と同じ | 20 件のうち 2 件 |
    | Sonnet の 21 件の訳し直し（44 語） | 最後の規則 | 44 語（最後の用語集）。指示文と入力は `system-prompt.md` と `batches/00.input.json` に記録した | 0 件 |

  - そのため、Haiku の「2回訳して変わった件数」には入力の違いが混ざる。20 件のうち2件は keep が違い（2件とも訳文が変わった）、指示文も証明書の1行が違う。Sonnet の1回目と2回目は、keep も指示文も同じだった。
  - 訳したときは、渡した keep と指示文を記録していなかった。上の表は、作業の履歴から当時の規則と用語集を戻して作り直したもので、各実行の `input-reconstructed/` に置いた（呼び出しごとの件数と id が記録と合うことを確かめた。それ以外は記録と照らし合わせられない）。README の手順で実行し直すと最後の規則と用語集で訳すので、どちらの全件の実行も、同じ入力ではやり直せない。
  - これからの実行のために、[cmd/claudetranslate](../../experiments/doc-translation/cmd/claudetranslate/main.go) は、渡した指示文（`system-prompt.md`）と呼び出しごとの入力（`batches/NN.input.json`）を書き出し、そのハッシュ値と、呼び出しごとの経過時間を記録するようにした。
- 結果:
  - どちらのモデルも、12 回の呼び出しがすべて1回で成功し、282 件の訳文が id の過不足なく返った。
  - 指示文に入れた 37 語の用語集での確かめ:
    - Haiku: 10 件が問題ありとされ、読んで分類すると、本当に直す必要があったのは2件だった（`--runtime-config` の `key=value` を「キーと値」と訳した、`--etcd-compaction-interval` の名詞の request を「要求」と訳した）。残りの8件は誤検出だった。
    - Sonnet: 8件が問題ありとされ、すべて誤検出だった。admission のプラグインの一覧、コントローラーの一覧、TLS の暗号スイートの一覧などの長い説明文も、一覧を崩さずに訳した。
  - 用語集の外の語では、どちらのモデルも用語がぶれた（読んで判定した内訳は [review.tsv](../../experiments/doc-translation/results/review.tsv) の 3.）。
    - Haiku は5語。apiserver（英語のまま 14 件、「API サーバー」6 件）、aggregator（英語のまま 3 件、「アグリゲーター」1 件）、reconciler（「リコンサイラー」1 件、「調整」2 件）、watch（英語のまま 3 件、「ウォッチ」1 件）、job（2件とも同じ説明文の中で job と「ジョブ」が混ざる）。
    - Sonnet は4語。signer（英語のまま 8 件、「署名者」1 件）、master（「マスター」4 件、英語のまま 1 件）、reconciler（英語のまま 2 件、「リコンサイラー」1 件）、aggregator（「アグリゲーター」3 件、英語のまま 1 件）。
    - ぶれない語も多い。Sonnet は apiserver を 20 件とも英語のまま、Haiku は signer を 9 件とも「署名者」にした。指示文の用語集に入れた 37 語では、決めた訳語と違う訳し方を本当にしたのは、Haiku の request の1件だけだった。
  - 読んで確かめた 24 件は、ぶれを見つけたあとに判定を見直した。Haiku は直す必要のあるものが2件（job と「ジョブ」が混ざる、apiserver を英語のまま残した）と軽微なもの（文末の句点がない）が1件、Sonnet は直す必要のあるものが2件（signer を英語のまま残した）だった。最初の判定では、ぶれの3件を軽微とし、apiserver の1件は見落としていた。
  - 2回訳すと、20 件のうち Haiku は 18 件、Sonnet は 19 件で訳文が変わった（言い回しの違い）。Haiku は keep が同じ 18 件に限ると 16 件である（[入力の違い](#案-claude-code-の非対話モードclaude--p)）。2回目の訳文も、37 語の用語集での確かめでは Haiku が 20 件すべて、Sonnet が 19 件（残りの1件は誤検出）問題なしだった。訳文は呼ぶたびに変わるので、[一度だけ訳して保存する方法](#同じ参照先を一度だけ訳して保存する方法)で、表示する訳文を固定する必要がある。
  - Haiku は出力のトークンの 70% を思考に使い、いくつかの呼び出しでは StructuredOutput を出し直していた（ターン数が3や5）。そのため Sonnet より時間がかかった。
  - Sonnet の 21 件の訳し直し:
    - 1回の呼び出しで、やり直しなしで 21 件が返った。
    - 用語集に足した4語のぶれはなくなった。全件に差し替えると、signer は 9 件とも「署名者」、master は 5 件とも Master、reconciler は 3 件とも「リコンサイラー」、aggregator は 4 件とも「アグリゲーター」になった（残りの master の1件は `master-count` の中の語で誤検出）。用語集に足したほかの3語も、job は 2 件とも Job、watch は 4 件とも watch でぶれていない。
    - apiserver は、訳し直した1件（`--kubernetes-service-node-port`）でも英語のまま残り、用語集の「APIサーバー」に従わなかった。ほかの 19 件も英語のままなので、20 件ともそろっていて、ぶれではない。モデルは指示文の決まり2（コードの識別子は原文のまま）を当てたと見ている（推測）。
    - 原文のまま残す語の崩れ、改行の違いは出なかった。機械的な確かめで問題とされた4件は、`master-count` の中の master、`api-server` の中の server（2件）、上の apiserver で、新しく出た問題はない。
    - 全件に差し替えた訳文で、用語集の外のぶれの候補（`mixedWords`）は 22 語になり、すべてを読んだ。どれも値や書式の名前（`"legacy"`、`resource[.group]#size`）、固有の名前（Coordinated Leader Election、JSON Web Key Set、OpenID Connect）、リソースの種類（Service、Secret、Node）、ヘッダーの値（`Connection: close`）で、この確かめで見つかるぶれはなかった（[review.tsv](../../experiments/doc-translation/results/review.tsv) の 5.）。
    - 一方で、訳した説明文どうしで訳語が違う形のぶれは残った。listen は、全件で「リッスン」2 件（`--bind-address`、`--service-account-signing-endpoint`）、「待ち受け」1 件（`--shutdown-send-retry-after`）に分かれている。`--service-account-signing-endpoint` は1回目の訳では「待ち受けている」で、signer のために訳し直したときに「リッスン」に変わり、多い側が入れ替わった（1回目も「待ち受け」2 件、「リッスン」1 件でぶれていた）。この形のぶれは、用語集の確かめにも `mixedWords` にも `term_usage.py` にも出ない。
    - 説明文を丸ごと訳し直すと、直したい語のほかの訳もずれる。訳し直す前と後の訳文を、説明文ごとにカタカナと漢字の語の集合で比べた（[term_diff.py](../../experiments/doc-translation/scripts/term_diff.py)、[term-diff.jsonl](../../experiments/doc-translation/results/claude-sonnet-glossary44/term-diff.jsonl)）。21 件のうち 20 件で語が変わり、listen の変化（「待」「受」が消え、「リッスン」が増えた）はこの比較で見つかった。ほかの変化は、用語集どおりに訳し直した語とその複合語（エンドポイントリコンサイラー、認可情報）と、言い回しの違い（指定と使用、前提と想定、維持と管理など）だった。maintains は「維持」から「管理」に変わったが、maintain を含む説明文はこの1件だけなので、説明文どうしのぶれではない（[review.tsv](../../experiments/doc-translation/results/review.tsv) の 5.）。
    - 21 件を読むと、直す必要のあるものはなく、軽微なものが2つあった。`--kubeconfig` の「the master flag」を「Master フラグ」と、用語集の Master をフラグの名前にまで当てたもの（1件）と、括弧を半角の `(` で書いたもの（括弧のある5件すべて。1回目の訳ではこの5件は全角の `（`）である。括弧の書き方は用語ではないが、1回目の全件の訳文でも全角と半角が混ざっており（全角を含むもの 31 件、半角だけのもの 24 件。半角には原文のまま残す語の中の括弧も含む）、表示の見た目がそろわない。
- 計測した値（282 件を1回訳したとき。時間は claude の出力の `duration_ms` と、プログラムで測った全体の時間。メモリは claude のプロセスの最大の常駐メモリを getrusage で測った。トークン数と費用は claude の出力の `usage` と `total_cost_usd`）:

  | 項目 | Haiku 5.5 | Sonnet 5.5 |
  | --- | --- | --- |
  | 全件を訳すまでの時間（同時に3つ） | 192 秒 | 85 秒 |
  | 呼び出しの時間の合計（1つずつ動かした場合の目安） | 475 秒 | 227 秒 |
  | 呼び出しの数 | 12 | 12 |
  | 入力のトークン数（キャッシュの書き込み＋読み出し＋そのほか） | 148,448 | 64,707 |
  | 出力のトークン数（うち思考） | 134,244（93,501） | 38,258（7,789） |
  | `total_cost_usd`（一覧の単価での見積もり。サブスクリプションなので課金はされない） | $0.083 | $0.567 |
  | claude のプロセスの最大の常駐メモリ | 292 MB | 287 MB |
  | 原文のまま残す語の崩れ（581 語のうち） | 1 語（1件） | 0 語 |
  | 37 語の用語集で問題ありとされた件数／そのうち本当に直す必要があったもの | 10 件／2件 | 8 件／0 件 |
  | 37 語の用語集で使わない訳語が出た件数（「要求」のみ。うち誤検出） | 3 件（2件） | 3 件（3件） |
  | 用語集の外でぶれた語 | 5 語 | 4 語 |
  | 44 語の用語集（あとから足した 7 語を含む）で問題なしとされた件数（282 件のうち） | 250 件 | 239 件 |
  | 2回訳して訳文が変わった件数（20 件のうち） | 18 件（keep が同じ 18 件では 16 件） | 19 件 |
  | 読んで確かめた 24 件のうち、直す必要があった件数 | 2 件（軽微 1 件） | 2 件 |

  Sonnet の 21 件の訳し直しで計測した値は次のとおり。

  | 項目 | 値 |
  | --- | --- |
  | 呼び出しの数（やり直しを含む） | 1 |
  | 全体の時間／`duration_ms` | 26.1 秒／25.5 秒 |
  | 入力のトークン数（キャッシュの書き込み 4,646＋読み出し 525＋そのほか 2） | 5,173 |
  | 出力のトークン数 | 4,396 |
  | `total_cost_usd`（一覧の単価での見積もり） | $0.063 |
  | 全件に差し替えたときの、原文のまま残す語の崩れ | 0 語 |
  | 全件に差し替えたときの、44 語の用語集で問題なしとされた件数（282 件のうち） | 254 件（問題とされた 28 件のうち 20 件は apiserver を英語のまま残したもの） |
  | 全件に差し替えたときの、`mixedWords` の候補のうちぶれだった語 | 0 語（候補 22 語） |
  | 全件に差し替えたときの、訳した説明文どうしで訳語が違う語（見つかったもの） | 1 語（listen） |
  | 訳し直す前と後で、カタカナと漢字の語が変わった件数 | 21 件のうち 20 件 |

  - 44 語の用語集で Sonnet の「問題なし」が Haiku より少ないのは、Sonnet が apiserver を 20 件とも英語のまま残し、あとから決めた「APIサーバー」と合わないためで、ぶれではない。
  - 実験の全体で、`claude -p` に訳させた英語は 119,097 文字で、`total_cost_usd` の合計は約 $0.77 だった（隔離の確かめの短い呼び出しは1回あたり $0.001 未満）。文字数は各実行の `run.json` の `chars` の合計で、内訳は次のとおり。全件の 52,971 文字は、下調べの見積もりの「1つの参照先で約 51,600 文字」に近い。
    - Haiku と Sonnet の全件: 52,971 文字ずつ、計 105,942 文字
    - Haiku と Sonnet の 20 件の訳し直し: 4,257 文字ずつ、計 8,514 文字
    - Sonnet の 21 件の訳し直し: 3,998 文字
    - 試しの2件: 643 文字（[claude-haiku-pilot](../../experiments/doc-translation/results/claude-haiku-pilot/run.json)）
  - 下調べの見積もり（1つの参照先あたり、Haiku で約 $0.02、Sonnet で約 $0.42）より多いのは、Haiku の思考のトークンと、1回の呼び出しごとに足される文脈と指示文による。指示文は用語集を含めて 2,208 文字で、トークン数は記録していない。試しの2件の入力は合計 3,110 トークンで、そこから2件の説明文と Claude Code が足す分を引くと、指示文は 2,300 トークン前後になる（推定）。
  - v1.37.0 で訳文を使い回せた割合は未実施。v1.37.0 のバイナリがマシンになく、ビルドするにはマシンの中を変える必要があるため。
- 実装と保守の手間:
  - 規約上の位置づけ: Claude Code の [Legal and compliance](https://code.claude.com/docs/en/legal-and-compliance) の「Authentication and credential use」に、次の記述がある（2026-12-06 に確認）。
    - "OAuth authentication is intended exclusively for purchasers of Claude Free, Pro, Max, Ultra, Team, and Enterprise subscription plans and is designed to support ordinary use of Claude Code and other native Anthropic applications."
    - "Developers building products or services that interact with Claude's capabilities, including those using the Agent SDK, should use API key authentication through Claude Console or a supported cloud provider."
    - "Anthropic does not permit third-party developers to offer Claude.ai login into their own applications, or to route requests through Free, Pro, Max, or Ultra plan credentials on behalf of their users. Moreover, developers may not collect, store, or intermediate Claude.ai credentials or session tokens — sign-in to a Claude account must complete through Anthropic's own flow."
    - "Nor does it prevent an end user from signing in to the unmodified Claude Code binary with their own Claude subscription, including where a platform hosts Claude Code as described under *Can customers offer Claude Code in their products?* above."

    判断の材料は次のとおり。
    - kaidoku-dev は、利用者が自分の手元で、手を加えていない Claude Code（`claude -p`）を呼ぶ。ほかの利用者の代わりに要求を中継することはない。認証情報の渡し方で、判断の材料が2つに分かれる。
      - 利用者がマシンの上で Claude Code にログインし、kaidoku-dev はその Claude Code をそのまま呼ぶ場合: kaidoku-dev は認証情報に触れない。最後の文（end user が自分のサブスクリプションで、手を加えていない Claude Code にログインする）に近い。
      - 画面のない Linux のマシンで、`claude setup-token` で作ったトークンを kaidoku-dev の設定から読み、子プロセスの `claude` に `CLAUDE_CODE_OAUTH_TOKEN` として渡す場合（下の「認証情報」）: kaidoku-dev がサブスクリプションのトークンを保存し、受け渡す。3つ目の文の "collect, store, or intermediate Claude.ai credentials or session tokens" に当たるかが論点になる。
    - 一方で、kaidoku-dev が2つ目の文の「products or services」に当たるかは、この記述からははっきりしない。

    そのため、採るなら人間の判断が要る。
  - 認証情報: kaidoku-dev を動かすマシンに Claude Code を入れ、ログインする。画面のない Linux のマシンでは、手元で `claude setup-token` を実行して1年有効の OAuth トークンを作り、`CLAUDE_CODE_OAUTH_TOKEN` として設定から渡す（[Authentication](https://code.claude.com/docs/en/authentication) の「Generate a long-lived token」）。トークンは1年で作り直す必要がある。Linux では、ログインした場合の認証情報は `~/.claude/.credentials.json`（モード 0600）に置かれる（同じページの「Credential management」）。このリポジトリの CI のレビューも同じ `CLAUDE_CODE_OAUTH_TOKEN` で動いている（[review.md](../development/review.md)）。
  - 費用: 従量課金にならないかわりに、サブスクリプションの利用枠を使う。利用枠は対話で使う Claude Code と共有になる。
  - 実行環境への依存: Claude Code の実行ファイル（このマシンで約 384 MB。`ls -L` で測った値で、results/ に記録なし）が要る。呼び出しごとに Claude Code が起動し、約 290 MB のメモリを使う。起動などにかかる時間は、呼び出しが1回だけの 20 件の訳し直しで、全体の時間と `duration_ms` の差が Haiku 448 ms、Sonnet 478 ms だった。全件の実行は呼び出しごとの経過時間を記録していなかったので、この差を出せない。
  - 追従: CLI のフラグや挙動はバージョンごとに変わる。たとえば `--bare` は将来 `-p` のデフォルトになると書かれている（headless のページの注記）。`--disallowedTools "*"` と `--json-schema` の組み合わせのように、フラグの組み合わせで動かなくなることもある。隔離のフラグと構造化した出力が使えることを、契約テストで確かめる必要がある。
  - 用語集と指示文: リポジトリの TSV とテンプレートに置き、バージョンをキャッシュのキーに含める。誤検出を減らすため、用語集の決まり（動詞の request、固有の名前）を育てる手間がかかる。

## 案: Argos Translate（オフラインの翻訳モデル）

- 仕組み: [Argos Translate](https://github.com/argosopentech/argos-translate) は、OpenNMT で学習したモデルを CTranslate2 で動かすオフラインの翻訳ライブラリである。API キーもネットワークも要らない（モデルの取得を除く）。英日のモデル（translate-en_ja 1.1、約 120 MB）は、公式のパッケージの一覧（[argospm-index](https://github.com/argosopentech/argospm-index) の `index.json`）から取った。用語集や、訳さない部分を指定する仕組みはない。実装は [argos/translate.py](../../experiments/doc-translation/argos/translate.py)。
- 試した内容: 282 件を、改行の数を保つため行ごとに訳した。次の2つのやり方を比べた。
  - raw: 説明文をそのまま渡す。
  - placeholder: 原文のまま残す語を `X0X` のような記号に置き換えてから訳し、訳したあとに戻す。記号の形は、`X0X`、`__0__`、`<x0>`、`ZXQ0` を短い文で試し、`__0__` 以外はコピーされたので、`X0X` を選んだ（この試しの出力は results/ に記録なし）。
- 結果:
  - placeholder のほうが原文のまま残す語を守れた（崩れは 581 語のうち raw で 103 語、placeholder で6語）。ただし、最初の実装では、数の語（`0`）が先に入れた記号（`X0X`）の中の数字まで置き換え、記号を壊した。置き換えを1回の走査にして直した（[test_translate.py](../../experiments/doc-translation/argos/test_translate.py)）。
  - 用語集を指定できないので、決めた訳語の欠けが 77 件、使わない訳語（名前空間、ポッド、機能ゲート、リーダー選挙など）が 53 件に出た。
  - 意味のエラーが多い。読んで確かめた 24 件のうち 19 件で直す必要があった。admission を「入学」、healthz を「ヘルツ」、standard out を「標準外」、in flight を「飛行中」と訳すなど、Kubernetes の文脈を取り違える。「〜を避ける」を「〜していない」と訳して意味が逆になったものもある。
  - 同じ入力で3回訳すと、282 件のうち、2回ずつの組で 7 件、8 件、12 件の訳文が変わった（CPU の複数のスレッドで動かしたためと見ている。推測）。3回の訳文は [repeats](../../experiments/doc-translation/results/argos-placeholder/repeats/) と `translations.json` にある。
  - 読んで確かめた 24 件は、規則を直し終える前の実行の出力（`repeats/reviewed-translations.json`）を読んだ。確定版と違うのは2件で、どちらのバージョンも直す必要があると判定した。
- 計測した値（282 件を1回訳したとき。時間とメモリは `/usr/bin/time -l` と getrusage で測った）:

  | 項目 | raw | placeholder |
  | --- | --- | --- |
  | 全件を訳すまでの時間（モデルの読み込みを除く） | 70 秒 | 55 秒 |
  | モデルの読み込み | 1.4 秒 | 1.8 秒 |
  | 最大の常駐メモリ | 649 MB | 611 MB |
  | 原文のまま残す語の崩れ（581 語のうち） | 103 語（49 件） | 6 語（5件） |
  | 37 語の用語集で問題なしとされた件数（282 件のうち） | 166 件 | 196 件 |
  | 37 語の用語集で、決めた訳語の欠け／使わない訳語が出た件数 | 80 件／50 件 | 77 件／53 件 |
  | 読んで確かめた 24 件のうち、直す必要があった件数 | 未実施 | 19 件 |
  | 費用 | 0（電気代のみ） | 0（電気代のみ） |

- 実装と保守の手間: Python の仮想環境が要り、依存に PyTorch、stanza、spaCy が入って約 870 MB になった（モデルを除く。`du -sh` で測った値で、results/ に記録なし）。Go のプログラムからは別のプロセスとして呼ぶことになる。モデルの更新は少なく、追従の手間は小さい。一方で、訳の質を上げる手段（用語集、指示）がない。

## 案: DeepL API

- 仕組み: `/v2/translate` に、`source_lang=EN`、`target_lang=JA` と、訳さずに残す語を `<x>…</x>` で囲んだ説明文を送る。`tag_handling=xml` と `ignore_tags=x` を指定すると、タグの中は訳されない（[XML handling](https://developers.deepl.com/docs/xml-and-html-handling/xml)）。用語集は `/v2/glossaries` に TSV か CSV で登録し、`glossary_id` で指定する。英語と日本語の組も作れ、1つのアカウントで 1,000 件まで持てる（[Glossaries](https://developers.deepl.com/docs/api-reference/glossaries)）。`context` で訳さない補足の文脈を渡せ、`show_billed_characters` で課金された文字数を応答に含められる（[Translate text](https://developers.deepl.com/docs/api-reference/translate)）。1回のリクエストは 128 KiB まで。
- 要件を満たす見込み: 中から高。訳さずに残す語はタグで確実に守れ、用語集も英日で使える。一方、用語集は語と語の対応だけなので、「Pod などは英語のまま残す」「です・ます調にそろえる」のような決まりは、用語集に1語ずつ足すか、`custom_instructions` で指定することになる。プランが Free と Pro から Developer と Growth へ移りつつあり、使えるプランを試す前に確かめる。
- 訳の質の確かめ方: 共通の確かめに加えて、`ignore_tags` の有無で訳文がどう変わるか（タグで文が切れて不自然にならないか）を比べる。人の目での確認は LLM の案と同じ 25 件で行い、結果を並べる。
- 一度だけ訳して保存する方法: 共通のとおり。キーに用語集の ID とバージョンを含める。
- 費用の見積もり（1つの参照先）:
  - 課金の単位は原文の文字数（Unicode のコードポイント）で、空白や改行も数える。`tag_handling` を `xml` か `html` にすると、タグとその属性は課金されない（[Usage count and billing in DeepL API](https://support.deepl.com/hc/en-us/articles/360020685720-Usage-count-and-billing-in-DeepL-API)）。
  - 前提: 訳す英語は 51,600 文字で、タグの分は数えない。
  - プランの量: Free は月 500,000 文字、Developer は合計 1,000,000 文字までで月ごとに戻らない、Growth は月額または年額に一定の文字数を含み、月 5,000 万文字までと公式のサポートのページにある（[DeepL API Free](https://support.deepl.com/hc/en-us/articles/360021200939-DeepL-API-Free)、[Usage count and billing in DeepL API](https://support.deepl.com/hc/en-us/articles/360020685720-Usage-count-and-billing-in-DeepL-API)）。1つの参照先はどのプランの無料の量にも収まり、Developer の 100 万文字で約 19 の参照先を訳せる。
  - 単価: 公式の料金ページは本文から単価を読み取れなかった（2026-12-06）。第三者のまとめ（[SimpleLocalize の比較記事](https://simplelocalize.io/blog/posts/ai-machine-translation-cost-comparison/)、2026 年 6 月時点）では、Growth の超過分を 100 万文字あたり $27.50 としている。この単価なら 1つの参照先で約 $1.42。試す前に公式の料金ページで確かめる。
- 実機で試す手順: LLM の案の手順 1 から 3 を共通に使う。訳さずに残す語を `<x>` で囲む前処理を作り、用語集を登録し、異なる説明文をすべて訳す。タグを外して原文の語と照合し、v1.37.0 でも同じことを行う。
- 計測する値: 全件を訳すまでの時間、リクエストの数、`billed_characters` の合計と費用、訳さずに残す語が崩れた件数、用語のぶれの件数、人の目での評価、v1.37.0 で使い回せた割合。
- 試した内容: API キーがないので未実施。キーなしで、公式のドキュメントで次のことを確かめた（2026-12-06）。
  - 用語集は、タイ語を除く DeepL が扱うすべての言語で作れる（[Glossaries](https://developers.deepl.com/docs/api-reference/glossaries) の "Currently you can create glossaries with any of the languages DeepL supports (with the exception of Thai)"）。英日の組も作れる。新しく作るなら、編集でき、1つの用語集に複数の言語の組を持てる v3 のエンドポイント（`POST /v3/glossaries`）が勧められている。1つの用語集は 10 MiB まで、1語は 1,024 バイトまで、1つのアカウントで 1,000 個まで。
  - `ignore_tags` に指定したタグの中は訳さずにそのまま返す（[XML handling](https://developers.deepl.com/docs/xml-and-html-handling/xml)）。Argos Translate の placeholder のやり方で、記号に置き換えて守ると語の崩れが 103 語から6語に減ったので、タグで囲む方法も語を守るのに効くと見ている（推測）。
  - DeepL API Free のサポートのページは、取得しようとすると 403 が返り、この日は読めなかった。プランの量と単価は、下調べのときの値（上の「費用の見積もり」）のまま。
- 結果: 未実施。要件の「同じ英語の用語を同じ日本語に訳す」は用語集で、「原文のまま残す」はタグで満たせる見込み。「Pod は英語のまま」「です・ます調」のような決まりは、用語集に1語ずつ足すか `custom_instructions` で指定する必要があり、訳の質は試すまで分からない。
- 計測した値: 未実施。

## 案: Google Cloud Translation

- 仕組み: Cloud Translation の Advanced（v3）の `translateText` に、`mimeType` を `text/html` にして送る。訳さずに残す語は `<span translate="no">` か `<span class="notranslate">` で囲む（[Troubleshooting の「How do I tell Cloud Translation - Advanced to not translate something?」](https://docs.cloud.google.com/translate/troubleshooting)）。用語集は TSV、CSV、TMX のファイルを Cloud Storage に置いて登録し、英日の一方向の用語集も作れる。NMT のモデルにも Translation LLM のモデルにも用語集を組み合わせられる（[Create and use glossaries](https://docs.cloud.google.com/translate/docs/advanced/glossary)）。
- 要件を満たす見込み: 中。訳さずに残す語と用語集の仕組みはそろっている。一方で、用語集を使うには Advanced と Cloud Storage のバケットが要り、認証情報もサービスアカウントの用意が要るので、ほかの2案より準備の手間が大きい。タグや空白も課金の対象になる。
- 訳の質の確かめ方: 共通の確かめを NMT と Translation LLM の両方で行い、人の目での確認はほかの案と同じ 25 件で行う。
- 一度だけ訳して保存する方法: 共通のとおり。キーにモデル（NMT か Translation LLM か）と用語集のバージョンを含める。
- 費用の見積もり（1つの参照先）:
  - 課金の単位は送った文字数で、空白、HTML のタグ、訳さないタグの中身も数える（[Cloud Translation pricing](https://cloud.google.com/translate/pricing)）。
  - 前提: 英語 51,600 文字に、訳さずに残す語を囲むタグ（`<span translate="no"></span>` で 29 文字）を 300 か所ほど足すと置き、約 61,000 文字。Translation LLM の出力も同じ文字数と置く。
  - 単価（2026-12-06 に確認）: NMT は 100 万文字あたり $20 で、月の最初の 500,000 文字は毎月 $10 のクレジットとして無料。Translation LLM は入力と出力がそれぞれ 100 万文字あたり $10。用語集の作成は課金されない。
  - 計算: NMT は無料の範囲に収まり、無料分を使い切っていれば 0.061 × $20 ≒ $1.22。Translation LLM は 0.061 × $10 + 0.061 × $10 ≒ $1.22。
- 実機で試す手順: LLM の案の手順 1 から 3 を共通に使う。Google Cloud のプロジェクト、サービスアカウント、Cloud Storage のバケットを用意し、用語集を登録する。NMT と Translation LLM のそれぞれで異なる説明文をすべて訳し、タグを外して照合する。v1.37.0 でも同じことを行う。
- 計測する値: 全件を訳すまでの時間、リクエストの数、課金された文字数と費用、訳さずに残す語が崩れた件数、用語のぶれの件数、人の目での評価、v1.37.0 で使い回せた割合、準備にかかった手順の数。
- 試した内容: API キー（サービスアカウント）がないので未実施。キーなしで、公式のドキュメントで次のことを確かめた（2026-12-06、[Create and use glossaries](https://docs.cloud.google.com/translate/docs/advanced/glossary)）。
  - 用語集のファイルは Cloud Storage のバケットに置き、`gs://` の URI で登録する。サービスアカウントにそのバケットを読む権限が要る。
  - 一方向の用語集は TSV、CSV、TMX で作れる。ファイルは全体で 10,485,760 バイトまで、1語は 1,024 バイト未満。
  - NMT、カスタマイズした NMT、Translation LLM のどれでも用語集を使える。文脈に合わせて用語集を当てる機能は Translation LLM だけにある。
- 結果: 未実施。用語集と訳さないタグの仕組みはそろっているが、Google Cloud のプロジェクト、課金の設定、サービスアカウント、Cloud Storage のバケットの用意が要り、この文書の案の中で準備の手間が最も大きい。
- 計測した値: 未実施。

## 選んだ案と理由

### 比べた結果

282 件（52,971 文字）を1回訳したときの値。Messages API、DeepL、Google Cloud Translation は API キーがないので未実施。

| 案 | 要件を満たすか | 全件の時間 | 費用（1つの参照先） | 読んだ 24 件で直す必要があった件数 | 実装と保守の手間 |
| --- | --- | --- | --- | --- | --- |
| `claude -p` Sonnet 5.5 | 機械的に見つけられる範囲では満たす（ぶれた語を用語集に足して 21 件を訳し直したあと）。1回目は、用語集の外の4語（signer など）でぶれた。訳し直して全件に差し替えると、原文のまま残す語の崩れはなく、用語集の語と `mixedWords` の候補にもぶれはなかった。訳した説明文どうしで訳語が違うぶれ（listen）は残った | 85 秒（訳し直しに 26 秒） | 利用枠（一覧の単価で $0.57、訳し直しに $0.06） | 2 件（1回目の signer のぶれ。訳し直しで直った） | Claude Code とログイン（または1年有効のトークン）が要る。CLI の変更への追従。サブスクリプションの OAuth トークンを使ってよいかは、規約上はっきりしない |
| `claude -p` Haiku 5.5 | 今の訳文では満たさない。原文のまま残す語の崩れが1件、用語集の 37 語で1件、用語集の外の5語でぶれた。訳し直しはしていない | 192 秒 | 利用枠（一覧の単価で $0.08） | 2 件（job と apiserver のぶれ） | Sonnet と同じ |
| Argos Translate（placeholder） | 満たさない。用語集を指定できず、用語の欠けとぶれが 100 件を超え、意味のエラーが多い | 55 秒 | 0 | 19 件 | Python と約 870 MB の依存。用語集を使えない |
| Messages API（Claude） | 未実施。同じモデルなので、訳の質は `claude -p` と同じ見込み（推測） | 未実施 | 従量課金（Sonnet で約 $0.57 の見込み） | 未実施 | API キーを設定で渡す。従量課金 |
| DeepL | 未実施 | 未実施 | 下調べの見積もりで約 $1.4 | 未実施 | API キーと用語集の登録 |
| Google Cloud Translation | 未実施 | 未実施 | 下調べの見積もりで約 $1.2 | 未実施 | プロジェクト、サービスアカウント、Cloud Storage が要る |

1回目の訳では、どの案も要件の「同じ英語の用語を同じ日本語に訳す」を満たさなかった。Haiku の訳文にも、Sonnet の1回目と同じ listen のぶれ（`cdfa10a6ca6d` が「待ち受け」、`8fa49413dfb3` と `8845c1237244` が「リッスン」）があり、どちらのモデルでもこの形のぶれは `mixedWords` の確かめをすり抜けた。Sonnet は、ぶれた語を用語集に足して、その語を含む説明文だけを訳し直すと、機械的に見つけられる範囲（44 語の用語集の語と、`mixedWords` の候補をすべて読んだ判定。判定したのはエージェント）では満たした。ただし、訳した説明文どうしで訳語が違う形のぶれは残っている。listen は「リッスン」と「待ち受け」に分かれており、このうち1件は訳し直しで「待ち受け」から「リッスン」に変わった。説明文を丸ごと訳し直すと、直したい語のほかの訳もずれることがある。この形のぶれは、用語集にない語では機械的に見つけられず、訳し直す前と後の比較（[term_diff.py](../../experiments/doc-translation/scripts/term_diff.py)）で見つかったのは訳し直した 21 件の中だけである。そのため、要件を完全に満たしたとは言えない。

### 選んだ案

人と相談し、フェーズ1では説明文を訳さず、参照先からビルドしたバイナリの `--help` の説明文を英語のまま表示することにした（#67、PR #68 で要件を変える）。理由は次の2つである。

- どの案も、要件の「同じ英語の用語を同じ日本語に訳す」を完全には満たさなかった。
- 本番で `claude -p` と Messages API のどちらを使うかに、利用規約に関わる判断が残っている。

英語の説明文をそのまま表示すれば、説明は参照先に対して常に最新になる。日本語での表示と翻訳はフェーズ2に移す。フェーズ2で訳すときは、このセクションの下の候補と論点から始める。listen を用語集に足して訳し直すことも、フェーズ2に送る。

以下は、相談の前に書いた候補と論点である。

どの案も要件を完全には満たさなかったので、[docs/experiments/README.md](README.md) の決まりに従い、次の論点を相談する。候補は、LLM（Claude の Sonnet）で訳す方法である。

- 訳した説明文どうしで訳語が違う形のぶれ（listen）が残り、機械的には見つけきれないことを受け入れて、Sonnet で進めてよいか。進めない場合は、listen を用語集に足して3件を訳し直し、全件を読んで確かめてから結論する。
- 本番で `claude -p` を使うか、API キーの Messages API にするか（下の2つ目と、[規約上の位置づけ](#案-claude-code-の非対話モードclaude--p)の論点）。

候補で進める場合は、次のようにする。

- 本番の実装（#37）は、Claude Code のドキュメントが製品やサービスに案内している、API キーでの Messages API をデフォルトの候補にする。モデルは設定で変えられるようにする。
- サブスクリプションの OAuth トークンで kaidoku-dev から `claude -p` を呼ぶ方法は、[規約上の位置づけ](#案-claude-code-の非対話モードclaude--p)のとおり、[Legal and compliance](https://code.claude.com/docs/en/legal-and-compliance) の記述からははっきりしない。採るなら人間の判断が要る。
- この実験の `claude -p` の結果は、同じモデルを Messages API で呼んだときの訳の質の根拠として使う。指示文、用語集、入力と出力の形は同じものを使えるので、質も同じと見ている（推測）。

理由は次のとおり。

- 試した中で要件に最も近かったのは、用語集を足して訳し直した Sonnet だった。機械的に見つけられる範囲では満たし、残ったぶれ（listen）は用語集に足せば同じ手順で直せる見込みである（推測）。指示文と用語集で、原文のまま残す語、Pod などを英語のまま残す決まり、文体をまとめて指定でき、admission のプラグインやコントローラーの長い一覧も崩さずに訳した。用語のぶれは、用語集に入れた語ではほぼ起きず、用語集の外の語で起きた。ぶれた語を用語集に足して訳し直すと、その語のぶれはなくなったが、訳し直した説明文の中のほかの語の訳がずれることがあった。Argos Translate は、用語集を指定できず、Kubernetes の文脈を取り違える誤訳が多く、要件を満たさなかった。
- Sonnet をデフォルトにする。Sonnet は原文のまま残す語の崩れがなく、用語集に入れた語での問題もなく、思考に使うトークンが少ないぶん Haiku より速かった。訳すのは参照先ごとに一度で、訳文を保存して使い回すので、費用（一覧の単価で Haiku の約 7 倍、1つの参照先で約 $0.57）は参照先ごとに1回だけかかる。
- 翻訳は要件の「周辺情報の取得元」の1つとして interface の外側に置くので、DeepL などを試せるようになったときは、実装を足して差し替えられる。

### 実装するときに必要なこと

- 訳したあとに、[実機で使った確かめ](#実機で使った確かめ)を全件に行う。
  - 原文のまま残す語の崩れがあれば訳し直し、それでも崩れるものは英語のまま表示してマークを付ける。
  - 用語集の確かめは誤検出があるので、訳し直しの条件にはせず、記録に残す。
- 用語集は、運用の中で育てる必要がある。最初の 37 語では、v1.36.0 の 282 件だけで、Sonnet で4語、Haiku で5語のぶれが出た。参照先やコンポーネントを増やすたびに、用語集にない語が出る。ぶれが見つかるたびに、その語を用語集に足す。listen もその候補である。
- ぶれの候補を挙げる確かめ（[mixed.go](../../experiments/doc-translation/check/mixed.go)）を本番でも使う。訳したあとに候補を挙げ、人が読んで、ぶれていた語を用語集に足し、その語を含む説明文だけを訳し直す。候補には値や固有の名前が多く混ざる（今回の訳文では 22 〜 32 語）ので、読む手間がかかる。訳した説明文どうしで訳語が違うものはこの確かめで見つけられないので、用語集に足した語は、訳され方の内訳（[term_usage.py](../../experiments/doc-translation/scripts/term_usage.py) と同じ集計）でも確かめる。
- 訳し直すときは、新しい訳と古い訳を語ごとに比べる確かめ（[term_diff.py](../../experiments/doc-translation/scripts/term_diff.py) と同じもの）を入れる。説明文を丸ごと訳し直すと、直したい語のほかの訳もずれる（今回の listen）。消えた語と増えた語を人が読み、ほかの説明文の訳語と違うものがあれば、用語集に足して訳し直すか、古い訳を残す。
- モデルは用語集に必ず従うわけではない。訳し直しでも、apiserver は用語集の「APIサーバー」に従わず、英語のまま残った。用語集の確かめは訳したあとにも続ける。apiserver を英語のまま残すか「APIサーバー」にするかは、用語集で決め直す（今の訳文は 20 件とも英語のままでそろっている）。
- 用語集に入れた語でも、フラグの名前（`master` フラグ）にまで訳語を当てることがある。括弧の全角と半角も呼び出しによって変わったので、表示をそろえるなら指示文で決める。
- 訳文は呼ぶたびに変わる（Sonnet で 20 件中 19 件）ので、[一度だけ訳して保存する方法](#同じ参照先を一度だけ訳して保存する方法)で表示する訳文を固定する。キーには、英語の説明文、モデル名、指示文と用語集のバージョンを含める。どの指示文と入力で訳したかを、訳文と一緒に残す。
- `(DEPRECATED: …)` の理由の文（kube-apiserver の `--admission-control` と `--enable-logs-handler`）は、今の取り出し方では説明文から外れて別の項目に入り、訳す対象に入らない。理由の文も訳す単位に加えるか、英語のまま表示するかを決める。
- `Hidden` で `--help` に出ないフラグの扱いは、まだ決めていない。
- `claude -p` を使うと決めた場合は、[案: Claude Code の非対話モード（claude -p）](#案-claude-code-の非対話モードclaude--p)の隔離のフラグと環境変数で呼び、`--safe-mode` と比べたうえで、隔離できていること（`system/init` の `tools` が StructuredOutput だけであること）と `structured_output` が返ることを契約テストで確かめる。
- v1.37.0 で訳文を使い回せる割合は、v1.37.0 のバイナリを用意できたときに測る。
