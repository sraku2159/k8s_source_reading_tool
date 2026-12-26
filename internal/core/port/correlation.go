package port

import (
	"context"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 拡張点: 観測する箇所と関連付けのルールの追加。どちらも定義だけを足して増やせる形にする。

// ProbeCatalog は観測する箇所の定義の集まり。
type ProbeCatalog interface {
	// ProbesFor は、参照先でのコンポーネントの観測する箇所を返す。定義がなければ空を返す。
	// 返す定義は domain.Probe.ValidatePoint と domain.Probe.ValidateExprs を満たす。行は参照先のバージョンで変わるので、行を観測する定義は
	// 参照先のバージョンごとに選び、知らないバージョンでは行を推測しない（その定義を返さない）。
	ProbesFor(ctx context.Context, component domain.ComponentName, src domain.ResolvedSource) ([]domain.Probe, error)
	// UnplacedFor は、参照先でのコンポーネントの定義のうち、参照先のソースに置けなかったので ProbesFor が返さないものを、
	// 理由と一緒に返す（#786）。返す定義の ID は、同じ参照先の ProbesFor の ID と重ならない。理由は
	// domain.UnplacedReason.Known を満たす。置けなかった定義がなければ空を返す。参照先のソースを確かめない実装は空を返す。
	UnplacedFor(ctx context.Context, component domain.ComponentName, src domain.ResolvedSource) ([]domain.UnplacedProbe, error)
	// IDs は、コンポーネントの定義の ID を、参照先によらずすべて返す。どの参照先でも、ProbesFor と UnplacedFor が返す定義の ID を
	// 含み、同じ ID を2つ返さない。まだビルドしていないコンポーネントでも、ID があるかを確かめられるようにする。
	IDs(ctx context.Context, component domain.ComponentName) ([]domain.ProbeID, error)
	// Check は、使う人が足した定義など、この集まりにない定義 p を、参照先のソースに置けるか確かめる。置けないと分かったときだけ、
	// 理由（domain.UnplacedReason.Known を満たす）と true を返す。置けるか、ソースからは分からない（ソースを確かめない実装も
	// 含む）なら false を返す。ProbesFor が返す定義には、同じ参照先で false を返す。
	Check(ctx context.Context, p domain.Probe, src domain.ResolvedSource) (domain.UnplacedProbe, bool, error)
}

// CorrelationRule は関連付けのルール。同じ入力には同じ結果を返す（状態を持たない）。
//
// 入力は観測の和型 domain.Observation（ステップになるイベントか、Service へのアクセスのどちらか1つ。
// docs/decisions/0030-service-access-events.md の案D）。ルールは扱う変種だけを見て、ほかの変種には何も返さない
// （Keys は空、Link は結ばない、Merges と Select の組に入れない）。どちらも持たない値にも何も返さない。
type CorrelationRule interface {
	// Name はルールの名前。domain.Link.Rule に入れる。
	Name() string
	// Keys は、観測から関連付けのキーを取り出す。
	Keys(o domain.Observation) []domain.CorrelationKey
	// Link は from から to への関連付けを判定し、根拠になったキーを返す。
	// 関連付けるときは、Keys(from) と Keys(to) の両方に含まれるキーを1つ以上返す。
	Link(from, to domain.Observation) (basis []domain.CorrelationKey, ok bool)
	// Merges は、1回の処理にまとまった観測の組を返す。各組は2つ以上の観測を含み、組どうしは重ならない。
	Merges(obs []domain.Observation) []domain.ObservationGroup
	// Select は、Link で結べた候補（links）から、残す関連付けを選ぶ。記録全体を見て決める規則（同じプロセスの中で
	// 直後の処理だけに結ぶ、同じ goroutine の次のイベントだけに結ぶ、ほかの観測がないときだけ結ぶ、など）はここで表す。
	//   - obs は観測した順に並んだ、ルールに渡す観測（Merges と同じ。捨てたイベントの通知を除く）。
	//   - links は、obs のうち Keys が共通する観測の組を Link で判定し、結べたものすべて。From、To は obs の
	//     添字で、From、To の順に並ぶ。
	//   - 返すのは links の部分集合。要素の From、To、Basis を変えない。すべて残すなら links をそのまま返す。
	//     同じプロセスの中の前後を表すルールは domain.NearestInComponent で絞れる。
	Select(obs []domain.Observation, links []domain.ObservationLink) []domain.ObservationLink
}

// ObjectIdentifier は、イベントが指す Kubernetes のオブジェクトを返す。トレースを送信したデータに関係する処理に
// 絞るのに使う（docs/decisions/0016-trace-filtering.md）。関連付けのルールと同じく、同じ入力には同じ結果を返す。
type ObjectIdentifier interface {
	// Objects は、イベントの取り出した値（domain.Event.Extracted）から分かるオブジェクトを返す。分からなければ空を返す。
	// 返す値の空の項目は「分からない」を表す。
	Objects(e domain.Event) []domain.ObjectRef
	// Created は、イベントがオブジェクトを作ったところを表すなら、作ったオブジェクトと true を返す。そうでなければ
	// false を返す。捨てたイベントの通知には false を返す。送信したオブジェクトが分からない記録（kubectl で送った
	// 記録）で、絞る起点を決めるのに使う（0016 の「記録の最初に作られたオブジェクト」）。
	Created(e domain.Event) (domain.ObjectRef, bool)
}
