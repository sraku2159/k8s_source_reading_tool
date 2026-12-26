// Package port は、要件の「実装方針」に挙げた拡張点ごとの interface を定義する。
//
// 個々の実装（Delve、コンテナのランタイム、GitHub、ファイルへの保存など）は internal/adapter 配下に置き、
// ここで定義した interface を満たす形にする。interface ごとに、次の3つをそろえる
// （CLAUDE.md の「構造の決まり」）。internal/archtest のテストが、3つがそろっているかを確かめる。
//
//   - 共通の契約テスト: internal/core/contract の Run<interface 名>
//   - フェイク実装: internal/adapter/<interface 名を小文字にしたもの>/fake と、その契約テスト
//   - 依存の向きのテスト: internal/archtest
//
// 1つの interface には1つの責務だけを持たせる。1つの責務とは、同じ状態を共有し、同じライフタイムを持つメソッドの
// 集まりを指す（docs/decisions/0004-single-responsibility.md）。1つの責務の中でも、使う側が一部だけに依存したい
// ときは、interface を分けてから、それらを埋め込んだだけの集約の interface（例: ComponentRuntime）にまとめる。
// 集約の interface は自分の契約テストを持たず、集約のフェイク実装（internal/adapter/<集約の名前を小文字にしたもの>/fake）が、
// 埋め込んだ interface の Run<名前> をすべて呼ぶ（docs/decisions/0003-single-responsibility-interfaces.md）。
//
// interface を変える PR と、個々の実装を足す PR は分け、interface の PR を先にマージする。
package port
