package port

import (
	"context"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 拡張点: 観測する箇所と関連付けのルールの追加。どちらも定義だけを足して増やせる形にする。

// ProbeCatalog は観測する箇所の定義の集まり。
type ProbeCatalog interface {
	// ProbesFor は、参照先でのコンポーネントの観測する箇所を返す。定義がなければ空を返す。
	// 返す定義は domain.Probe.ValidatePoint と domain.Probe.ValidateExprs を満たす。行は参照先の版で変わるので、行を観測する定義は
	// 参照先の版ごとに選び、知らない版では行を推測しない（その定義を返さない）。
	ProbesFor(ctx context.Context, component domain.ComponentName, src domain.ResolvedSource) ([]domain.Probe, error)
}

// CorrelationRule は関連付けのルール。同じ入力には同じ結果を返す（状態を持たない）。
type CorrelationRule interface {
	// Name はルールの名前。domain.Link.Rule に入れる。
	Name() string
	// Keys は、イベントから関連付けのキーを取り出す。
	Keys(e domain.Event) []domain.CorrelationKey
	// Link は from から to への関連付けを判定し、根拠になったキーを返す。
	// 関連付けるときは、Keys(from) と Keys(to) の両方に含まれるキーを1つ以上返す。
	Link(from, to domain.Event) (basis []domain.CorrelationKey, ok bool)
	// Merges は、1回の処理にまとまったイベントの組を返す。各組は2つ以上のイベントを含み、組どうしは重ならない。
	Merges(events []domain.Event) []domain.EventGroup
	// Select は、Link で結べた候補（links）から、残す関連付けを選ぶ。記録全体を見て決める規則（同じプロセスの中で
	// 直後の処理だけに結ぶ、同じ goroutine の次のイベントだけに結ぶ、ほかの観測がないときだけ結ぶ、など）はここで表す。
	//   - events は観測した順に並んだ、ルールに渡すイベント（Merges と同じ。捨てたイベントの知らせを除く）。
	//   - links は、events のうち Keys が共通するイベントの組を Link で判定し、結べたものすべて。From、To は events の
	//     添字で、From、To の順に並ぶ。
	//   - 返すのは links の部分集合。要素の From、To、Basis を変えない。すべて残すなら links をそのまま返す。
	//     同じプロセスの中の前後を表すルールは domain.NearestInComponent で絞れる。
	Select(events []domain.Event, links []domain.EventLink) []domain.EventLink
}

// ObjectIdentifier は、イベントが指す Kubernetes のオブジェクトを返す。トレースを送信したデータに関係する処理に
// 絞るのに使う（docs/decisions/0016-trace-filtering.md）。関連付けのルールと同じく、同じ入力には同じ結果を返す。
type ObjectIdentifier interface {
	// Objects は、イベントの取り出した値（domain.Event.Extracted）から分かるオブジェクトを返す。分からなければ空を返す。
	// 捨てたイベントの知らせ（domain.Event.Lost）には空を返す。返す値の空の項目は「分からない」を表す。
	Objects(e domain.Event) []domain.ObjectRef
	// Created は、イベントがオブジェクトを作ったところを表すなら、作ったオブジェクトと true を返す。そうでなければ
	// false を返す。捨てたイベントの知らせには false を返す。送信したオブジェクトが分からない記録（kubectl で送った
	// 記録）で、絞る起点を決めるのに使う（0016 の「記録の最初に作られたオブジェクト」）。
	Created(e domain.Event) (domain.ObjectRef, bool)
}
