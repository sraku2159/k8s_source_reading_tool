// Package usecasetest は、internal/core/usecase のユースケースを、internal/adapter 配下の偽の実装と
// 組み合わせて確かめる（要件の「実装方針」の「偽の実装でのテスト」）。
//
// 中心のパッケージ（internal/core 配下）は、テストのファイルも含めて、標準ライブラリと中心のパッケージしか
// import できない（internal/archtest）。偽の実装は internal/adapter 配下にあるので、それを使うテストは
// 中心の外のこのパッケージに置く。このパッケージにはテストのファイルだけを置く。
package usecasetest
