// Package port は、要件の「実装方針」に挙げた拡張点ごとの interface を定義する。
//
// 個々の実装（Delve、OrbStack、GitHub、ファイルへの保存など）は internal/adapter 配下に置き、
// ここで定義した interface を満たす形にする。interface ごとに、次の3つをそろえる
// （CLAUDE.md の「構造の決まり」）。internal/archtest のテストが、3つがそろっているかを確かめる。
//
//   - 共通の契約テスト: internal/core/contract の Run<interface 名>
//   - 偽の実装: internal/adapter/<interface 名を小文字にしたもの>/fake と、その契約テスト
//   - 依存の向きのテスト: internal/archtest
//
// interface を変える PR と、個々の実装を足す PR は分け、interface の PR を先にマージする。
package port
