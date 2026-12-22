package port

import (
	"context"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// FactSource は、参照先で使える機能を決めるための事実を調べる（拡張点: 事実の出どころの追加。
// docs/decisions/0036-dynamic-capabilities.md の案B）。--help、バイナリの DWARF、クラスタの discovery のように、
// 出どころごとに実装を1つ作る。事実から候補を選ぶ処理（domain.SelectCandidate）は I/O を持たず、I/O はここだけが持つ。
type FactSource interface {
	// Kinds は、この実装が調べる事実の種類を返す。1つ以上で、重ならない。いつ呼んでも同じものを返す。
	Kinds() []domain.FactKind
	// Facts は、target について keys の事実を調べて返す。keys の種類は、すべて Kinds にあるもの。
	//   - 返す Facts は、keys のそれぞれを、あった（domain.FactPresent）、なかった（FactAbsent）、分からなかった
	//     （FactUnknown、理由を添える）のどれかで持つ。keys にない事実は入れない。
	//   - 「なかった」にするのは、調べ終えて、ないと分かったときだけにする。途中で失敗したときと、対象の形を読めない
	//     ときは「分からなかった」にする。
	//   - 1つも調べられないとき（バイナリがない、クラスタにつながらない）と、ctx が終わったときは、error を返す。
	//     まだビルドしていなければ domain.ErrNotReady を包む。
	//   - keys が空なら、何も調べずに空の Facts を返す。
	Facts(ctx context.Context, target domain.FactTarget, keys []domain.FactKey) (domain.Facts, error)
}
