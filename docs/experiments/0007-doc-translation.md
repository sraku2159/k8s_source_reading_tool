# 0007 英語のドキュメントの翻訳

- 関係する Issue: #8
- 状態: 下調べ済み（実機での試行待ち）
- 試した環境: 下調べはソースの読解と公式のドキュメントで行った（2026-12-06）。Kubernetes の参照先は v1.36.0（コミット `ecf6dece`）。kubernetes/website は main（コミット `ee8a16e`）と、v1.36 のドキュメントのサイト（v1-36.docs.kubernetes.io）を見た。ビルド、翻訳の API の呼び出し、時間の計測はまだ行っていない。実機で試すときに、マシン、OS、使ったモデルやプランをここに書く。
- 下調べに使った資料: Kubernetes v1.36.0 のソース、kubernetes/website の生成済みリファレンスと日本語のページ、Claude、DeepL、Google Cloud Translation の公式のドキュメントと料金のページ（各案の出典としてこの文書に載せたリンク）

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
- `Hidden` のフラグは一覧から外れる（[flag.go#L712](https://github.com/kubernetes/kubernetes/blob/v1.36.0/vendor/github.com/spf13/pflag/flag.go?plain=1#L712)）。`MarkDeprecated` は `Hidden` も立てる（[flag.go#L432](https://github.com/kubernetes/kubernetes/blob/v1.36.0/vendor/github.com/spf13/pflag/flag.go?plain=1#L432)）。kube-apiserver の `--admission-control` などは `MarkDeprecated` されている（[admission.go#L83](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/kubeapiserver/options/admission.go?plain=1#L83)、[options.go#L134](https://github.com/kubernetes/kubernetes/blob/v1.36.0/cmd/kube-apiserver/app/options/options.go?plain=1#L134)）。この種類のフラグは `--help` の一覧から外れるため、「ドキュメントと一致」の基準になる説明文を `--help` から取れない。設定値の一覧でどう扱うか（一覧から外すか、ソースの説明を英語のまま出すか）は、実装の前に決める必要がある。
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
- v1.36.0 の数は、v1.37 相当の main の数とは少し違うはずで（推測）、実機で `--help` から数え直す。

### feature gate の説明の出どころ

- `--feature-gates` の説明文のうち、各 feature gate について出るのは `名前=true|false (段階 - default=値)` だけである（[feature_gate.go#L109](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/component-base/featuregate/feature_gate.go?plain=1#L109)）。GA、Deprecated、PreAlpha のものは一覧から外れる（[feature_gate.go#L1009](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/component-base/featuregate/feature_gate.go?plain=1#L1009)）。一覧は compatibility のレジストリで `kube:` などのコンポーネント名を付けて並べる（[registry.go#L264](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/component-base/compatibility/registry.go?plain=1#L264)）。
- 各 feature gate の意味の説明は、`pkg/features/kube_features.go` の定数の上の Go のコメントに書かれている（[kube_features.go#L31](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/features/kube_features.go?plain=1#L31) のテンプレートと、[#L42](https://github.com/kubernetes/kubernetes/blob/v1.36.0/pkg/features/kube_features.go?plain=1#L42) からの例）。もう1つの出どころは kubernetes/website の feature gate のページである。
- 要件で feature gate について表示するのは、有効かどうか、デフォルト値、段階で、これらは `--help` の一覧と `VersionedSpecs` から取れる。要件に挙がっているのはこの3つなので、この実験では `--feature-gates` フラグそのものの説明文だけを訳す対象にする。

### 日本語のドキュメントの状況

- kubernetes.io の日本語の「コマンドラインツールのリファレンス」では、kube-apiserver、kube-controller-manager、kube-scheduler、kubelet、kube-proxy のページは英語のページ（`(EN)` の印）を表示する。日本語で書かれているのはフィーチャーゲートと Kubelet 認証/認可のページだけである（[日本語の一覧](https://kubernetes.io/ja/docs/reference/command-line-tools-reference/)、[v1.36 の日本語の一覧](https://v1-36.docs.kubernetes.io/ja/docs/reference/command-line-tools-reference/)。どちらも 2026-12-06 に確認）。
- 日本語のフィーチャーゲートのページは1枚の表の形で、表に出てくる版は 1.27 が一番新しい（[日本語のフィーチャーゲート](https://kubernetes.io/ja/docs/reference/command-line-tools-reference/feature-gates/)）。v1.36 の内容とは合わない。
- 結論として、v1.36.0 を参照先にすると、コントロールプレーンの4つのコンポーネントの説明はすべて英語から訳すことになる。

## 説明文の取り出し方

候補は3つある。

- `--help` の出力を解析する（第一候補）。受入条件の定義が `--help` の説明文なので、取り出したものがそのまま基準になる。解析の決まりは次のとおり。
  - 出力をパイプかファイルに向けて、折り返しのない形にする（[term.go#L29](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/component-base/term/term.go?plain=1#L29)）。
  - `<名前> flags:` の行でセクションを切り替える。
  - 2文字または6文字の空白に続けて `-x, --名前` または `--名前` で始まる行を、新しいフラグの始まりとする。それより深く字下げされた行は、直前のフラグの説明文の続き（説明文の中の改行）として連結する。
  - 末尾の `(DEPRECATED: …)` と `(default …)` は pflag が付け足したものなので、末尾から順に外して、デフォルト値の欄に移す。説明文そのものが `(default …)` で終わるフラグがないかは、実機の出力で確かめる。
  - kubernetes/website の生成済みリファレンスでは、説明文の中に `(default:1.36)` のような書き方が1件ずつある（`--emulated-version` の周辺）。末尾の `(default …)` と形が違うので区別できる見込み。
- ソースから取り出す。説明文の多くは実行時に連結や `fmt.Sprintf` で作られるので、Go の構文木から文字列を取り出しても `--help` と一致しない。そのため、この方法は候補から外す。
- 参照先のコマンド（`app.NewAPIServerCommand()` など）を呼び出し、`cmd.Flags().VisitAll` で `Usage`、`DefValue`、`Deprecated`、`Hidden` を JSON に出す小さな Go のプログラムを、Kubernetes のリポジトリの外に置いてビルドする。解析の誤りがなく、`Hidden` のフラグの説明も取れる。代わりに、参照先ごとにこのプログラムを Kubernetes の go.mod に合わせてビルドする手間がかかる。`--help` の解析で困ったときの予備の案にする。

## 日本語のドキュメントが参照先と同じバージョンかの判定

1. 参照先の版を決める。参照先のコミットで `git describe --tags` を実行し、`v1.X.Y` から `1.X` を取る。タグからずれたコミットやブランチも、いったん直近のタグの `1.X` を使う。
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
- 訳したあと、取り出した語がすべて同じ回数だけ訳文に現れるかを機械的に確かめる。崩れたものは訳し直すか、英語のまま表示して印を付ける。

### 用語のぶれを防ぐ方法

- 英語と日本語の用語の対応表（用語集）をリポジトリに置く。最初の版は kubernetes.io の日本語の[標準化用語集](https://kubernetes.io/ja/docs/reference/glossary/)から作り、Pod、Node などカタカナにせず英語のまま残す語も決める。
- 訳したあと、用語集の英語の語を含む説明文の訳に、決めた日本語が入っているかを確かめる。別の訳語（例: 「フィーチャーゲート」と「機能ゲート」）が混ざっていないかも、訳文の全体を数えて確かめる。

### 同じ参照先を一度だけ訳して保存する方法

- 訳文は、英語の説明文、翻訳の方法（サービス名とモデル名）、用語集の版、指示文の版をまとめたもののハッシュ値をキーにして保存する。
- 参照先ごとに「フラグ名から英語の説明文のハッシュ値への対応」を保存する。表示するときは、参照先の `--help` から取った説明文のハッシュ値で訳文を引く。これで「日本語ではその翻訳と一致」を、ハッシュ値の一致として確かめられる。
- 英語の説明文が同じなら、コンポーネントや参照先が違っても同じ訳文を使い回す。3つのコンポーネントの 376 件のうち、異なる説明文は 279 件なので、最初の参照先でも約3割を節約できる。次の版の参照先では、変わった説明文だけを訳す。
- 保存先は、トレースの保存先と同じく差し替えられる形にし、最初はファイルにする。翻訳のサービスは「周辺情報の取得元」の1つとして interface の外側に置き、契約テストと偽の実装をそろえる（[実装方針](../requirements.md#実装方針)）。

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
  3. 用語集の最初の版を作る。
  4. API キーを設定で渡し、Haiku 5.5 と Sonnet 5.5 で異なる説明文をすべて訳す。
  5. 訳さずに残す語と用語の確かめ、2回訳したときの違い、人の目での確認を行う。
  6. 参照先を v1.37.0 に変えて同じことを行い、保存した訳文を使い回せた割合を記録する。
- 計測する値: 全件を訳すまでの時間、リクエストの数、API の応答の `usage` の入力と出力のトークン数と、そこから計算した費用、訳さずに残す語が崩れた件数、用語のぶれの件数、2回訳して違いの出た件数、人の目での評価（20 件と長い5件のうち、直す必要があった件数）、v1.37.0 で訳文を使い回せた割合。
- 試した内容: 未実施
- 結果: 未実施
- 計測した値: 未実施

## 案: DeepL API

- 仕組み: `/v2/translate` に、`source_lang=EN`、`target_lang=JA` と、訳さずに残す語を `<x>…</x>` で囲んだ説明文を送る。`tag_handling=xml` と `ignore_tags=x` を指定すると、タグの中は訳されない（[XML handling](https://developers.deepl.com/docs/xml-and-html-handling/xml)）。用語集は `/v2/glossaries` に TSV か CSV で登録し、`glossary_id` で指定する。英語と日本語の組も作れ、1つのアカウントで 1,000 件まで持てる（[Glossaries](https://developers.deepl.com/docs/api-reference/glossaries)）。`context` で訳さない補足の文脈を渡せ、`show_billed_characters` で課金された文字数を応答に含められる（[Translate text](https://developers.deepl.com/docs/api-reference/translate)）。1回のリクエストは 128 KiB まで。
- 要件を満たす見込み: 中から高。訳さずに残す語はタグで確実に守れ、用語集も英日で使える。一方、用語集は語と語の対応だけなので、「Pod などは英語のまま残す」「です・ます調にそろえる」のような決まりは、用語集に1語ずつ足すか、`custom_instructions` で指定することになる。プランが Free と Pro から Developer と Growth へ移りつつあり、使えるプランを試す前に確かめる。
- 訳の質の確かめ方: 共通の確かめに加えて、`ignore_tags` の有無で訳文がどう変わるか（タグで文が切れて不自然にならないか）を比べる。人の目での確認は LLM の案と同じ 25 件で行い、結果を並べる。
- 一度だけ訳して保存する方法: 共通のとおり。キーに用語集の ID と版を含める。
- 費用の見積もり（1つの参照先）:
  - 課金の単位は原文の文字数（Unicode のコードポイント）で、空白や改行も数える。`tag_handling` を `xml` か `html` にすると、タグとその属性は課金されない（[Usage count and billing in DeepL API](https://support.deepl.com/hc/en-us/articles/360020685720-Usage-count-and-billing-in-DeepL-API)）。
  - 前提: 訳す英語は 51,600 文字で、タグの分は数えない。
  - プランの量: Free は月 500,000 文字、Developer は合計 1,000,000 文字までで月ごとに戻らない、Growth は月額または年額に一定の文字数を含み、月 5,000 万文字までと公式のサポートのページにある（[DeepL API Free](https://support.deepl.com/hc/en-us/articles/360021200939-DeepL-API-Free)、[Usage count and billing in DeepL API](https://support.deepl.com/hc/en-us/articles/360020685720-Usage-count-and-billing-in-DeepL-API)）。1つの参照先はどのプランの無料の量にも収まり、Developer の 100 万文字で約 19 の参照先を訳せる。
  - 単価: 公式の料金ページは本文から単価を読み取れなかった（2026-12-06）。第三者のまとめ（[SimpleLocalize の比較記事](https://simplelocalize.io/blog/posts/ai-machine-translation-cost-comparison/)、2026 年 6 月時点）では、Growth の超過分を 100 万文字あたり $27.50 としている。この単価なら 1つの参照先で約 $1.42。試す前に公式の料金ページで確かめる。
- 実機で試す手順: LLM の案の手順 1 から 3 を共通に使う。訳さずに残す語を `<x>` で囲む前処理を作り、用語集を登録し、異なる説明文をすべて訳す。タグを外して原文の語と照合し、v1.37.0 でも同じことを行う。
- 計測する値: 全件を訳すまでの時間、リクエストの数、`billed_characters` の合計と費用、訳さずに残す語が崩れた件数、用語のぶれの件数、人の目での評価、v1.37.0 で使い回せた割合。
- 試した内容: 未実施
- 結果: 未実施
- 計測した値: 未実施

## 案: Google Cloud Translation

- 仕組み: Cloud Translation の Advanced（v3）の `translateText` に、`mimeType` を `text/html` にして送る。訳さずに残す語は `<span translate="no">` か `<span class="notranslate">` で囲む（[Troubleshooting の「How do I tell Cloud Translation - Advanced to not translate something?」](https://docs.cloud.google.com/translate/troubleshooting)）。用語集は TSV、CSV、TMX のファイルを Cloud Storage に置いて登録し、英日の一方向の用語集も作れる。NMT のモデルにも Translation LLM のモデルにも用語集を組み合わせられる（[Create and use glossaries](https://docs.cloud.google.com/translate/docs/advanced/glossary)）。
- 要件を満たす見込み: 中。訳さずに残す語と用語集の仕組みはそろっている。一方で、用語集を使うには Advanced と Cloud Storage のバケットが要り、認証情報もサービスアカウントの用意が要るので、ほかの2案より準備の手間が大きい。タグや空白も課金の対象になる。
- 訳の質の確かめ方: 共通の確かめを NMT と Translation LLM の両方で行い、人の目での確認はほかの案と同じ 25 件で行う。
- 一度だけ訳して保存する方法: 共通のとおり。キーにモデル（NMT か Translation LLM か）と用語集の版を含める。
- 費用の見積もり（1つの参照先）:
  - 課金の単位は送った文字数で、空白、HTML のタグ、訳さないタグの中身も数える（[Cloud Translation pricing](https://cloud.google.com/translate/pricing)）。
  - 前提: 英語 51,600 文字に、訳さずに残す語を囲むタグ（`<span translate="no"></span>` で 29 文字）を 300 か所ほど足すと置き、約 61,000 文字。Translation LLM の出力も同じ文字数と置く。
  - 単価（2026-12-06 に確認）: NMT は 100 万文字あたり $20 で、月の最初の 500,000 文字は毎月 $10 のクレジットとして無料。Translation LLM は入力と出力がそれぞれ 100 万文字あたり $10。用語集の作成は課金されない。
  - 計算: NMT は無料の範囲に収まり、無料分を使い切っていれば 0.061 × $20 ≒ $1.22。Translation LLM は 0.061 × $10 + 0.061 × $10 ≒ $1.22。
- 実機で試す手順: LLM の案の手順 1 から 3 を共通に使う。Google Cloud のプロジェクト、サービスアカウント、Cloud Storage のバケットを用意し、用語集を登録する。NMT と Translation LLM のそれぞれで異なる説明文をすべて訳し、タグを外して照合する。v1.37.0 でも同じことを行う。
- 計測する値: 全件を訳すまでの時間、リクエストの数、課金された文字数と費用、訳さずに残す語が崩れた件数、用語のぶれの件数、人の目での評価、v1.37.0 で使い回せた割合、準備にかかった手順の数。
- 試した内容: 未実施
- 結果: 未実施
- 計測した値: 未実施

## 選んだ案と理由

下調べの時点での見立てを書く。実機で試した結果で決め直す。

- 説明文は `--help` の出力を解析して取り出す。受入条件の基準そのものなので、英語の説明は作りで一致する。
- 日本語のコンポーネントのリファレンスは v1.36 にも main にもないので、当面はすべて訳す。日本語のファイルが現れたときに備えて、[判定](#日本語のドキュメントが参照先と同じバージョンかの判定)の手順は実装しておく。
- 費用はどの案も 1つの参照先で数ドル以下で、決め手にならない。説明文を英語の文のハッシュ値で保存して使い回すので、2つ目以降の参照先はさらに小さくなる。
- 第一候補は LLM の API（Claude）と見ている。訳さずに残す語、英語のまま残す語、文体の決まりを1つの指示文で扱え、JSON の形で受け取れるため。Haiku 5.5 で質が足りるかを最初に確かめ、足りなければ Sonnet 5.5 にする。
- DeepL はタグで語を確実に守れる点が強く、LLM の訳と人の目で並べて比べる相手にする。Google Cloud Translation は準備の手間が大きいので、3番目に試す。
- README の決まりどおり、1つの案がうまくいっても残りの案も試し、計測した値を並べてから選ぶ。
