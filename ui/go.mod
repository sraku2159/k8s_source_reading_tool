// この go.mod は、ui/ をリポジトリの直下の Go のモジュールから外すためだけに置く。
// ui/node_modules には .go のファイルを含む npm のパッケージ（flatted など）があり、
// 直下のモジュールに含まれると `go vet ./...` や `go test ./...` がそれをビルドしようとする。
module github.com/sraku2159/k8s_source_reading_tool/ui

go 1.27.4
