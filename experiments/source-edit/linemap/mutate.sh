#!/usr/bin/env bash
# mutate.sh は、linemap の要の部分に変異を1つずつ入れ、テストが落ちることを確かめてから元に戻す。
set -euo pipefail
cd "$(dirname "$0")"
backup=$(mktemp)
cp linemap.go "$backup"
trap 'cp "$backup" linemap.go; rm -f "$backup"' EXIT
for m in 's/delta += h.NewLen - h.OldLen/delta += h.OldLen - h.NewLen/' 's/if line < end {/if line < end-1 {/' 's/if line < start {/if line <= start {/'; do
	cp "$backup" linemap.go
	sed -i "$m" linemap.go
	if go test ./... >/dev/null 2>&1; then
		echo "survived: $m"
		exit 1
	fi
	echo "killed: $m"
done
