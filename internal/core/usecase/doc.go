// Package usecase は、internal/core/port の拡張点を組み合わせて、要件の機能を実現するユースケースを定義する。
//
// このパッケージが import するのは、標準ライブラリと internal/core 配下のパッケージだけにする
// （CLAUDE.md の「構造の決まり」）。個々の実装は、組み立てるときに port の interface として渡す。
// フェイク実装を使ったテストは、中心の外の internal/usecasetest に置く。
package usecase
