package uprobe

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// tracefs の uprobe の名前（Issue #360）。
//
// tracefs はホストのカーネルに1つしかなく、すべてのコンテナで共有される。名前が重なると、カーネルは別の位置の probe を
// 既存のイベントに兄弟として足し、その tracepoint の perf event を開くとカーネルが落ちることがある（OrbStack の
// カーネル 7.2 で、VM ごと止まった）。そのため名前は、コンテナの中の PID のようなコンテナごとに重なる値ではなく、プロセスごとの
// 乱数（所有者の ID）で作り、ホスト全体で重ならないようにする。
//
// 名前は kaidoku_<所有者の ID>/p<番号>_<作った時刻の Unix 秒>。
//   - 所有者の IDは、プロセスが起動するたびに作る 64 ビットの乱数（16桁の16進数）。
//   - 番号は、プロセスの中で付けるたびに1つずつ増やす。
//   - 時刻は、残りを消すとき（staleTracefsEvents）に、ほかのプロセスが作った直後でまだ perf event を開いていない
//     uprobe を消さないために使う。
//
// カーネルの決まりで、グループとイベントの名前は英字か _ で始まり、英数字と _ だけで、それぞれ 64 文字まで。
const (
	tracefsGroup = "kaidoku_"
	// tracefsStaleAge より前に作った、ほかの所有者の uprobe を、使われていなければ残りとみなす。付けるときは作って
	// すぐに perf event を開くので、使われずにこれだけ経つことはない。
	tracefsStaleAge = time.Minute
	// tracefsNameMax は、カーネルのグループとイベントの名前の長さの上限（MAX_EVENT_NAME_LEN から終わりの NUL を
	// 除いたもの）。
	tracefsNameMax = 63
)

// tracefsOwner は、このプロセスの所有者の ID。
var tracefsOwner = mustNewTracefsOwner()

func mustNewTracefsOwner() string {
	o, err := newTracefsOwner(rand.Reader)
	if err != nil {
		panic(fmt.Sprintf("uprobe: make a tracefs owner: %v", err))
	}
	return o
}

// newTracefsOwner は、r から読んだ 8 バイトで所有者の ID（16桁の16進数）を作る。
func newTracefsOwner(r io.Reader) (string, error) {
	var b [8]byte
	if _, err := io.ReadFull(r, b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// tracefsEventName は、所有者 owner が seq 番目に、now に作る uprobe の名前（グループ/イベント）を返す。
func tracefsEventName(owner string, seq uint64, now time.Time) string {
	return fmt.Sprintf("%s%s/p%d_%d", tracefsGroup, owner, seq, now.Unix())
}

var (
	// ownedGroup は、このツールが作るグループ。いまの形（所有者の ID）と、前のバージョンの形（コンテナの中の PID）。
	ownedGroup  = regexp.MustCompile(`^` + tracefsGroup + `(?:([0-9a-f]{16})|[0-9]+)$`)
	timedEvent  = regexp.MustCompile(`^p[0-9]+_([0-9]+)$`)
	legacyEvent = regexp.MustCompile(`^p[0-9]+$`)
)

// staleTracefsEvents は、uprobe_events の行 lines から、残りとみなして消してよい uprobe の名前を返す。
//   - 所有者 owner（このプロセス）のものは消さない。
//   - いまの形で、ほかの所有者が now から tracefsStaleAge より前に作ったもの。
//   - 前のバージョンの形（kaidoku_<PID>/p<番号>）のもの。前のバージョンはコンテナの中の PID で名前を作り、生きているかを確かめられないため。
//
// ほかのツール（kaidoku_probecheck など）と、形の合わない名前には触らない。返したものでも、まだ perf event で使われて
// いればカーネルが消すのを断る（EBUSY）ので、生きているプロセスの uprobe は消えない。I/O を持たない。
func staleTracefsEvents(lines []string, owner string, now time.Time) []string {
	var out []string
	for _, line := range lines {
		// 例: p:kaidoku_0123456789abcdef/p1_1765600000 /path/to/bin:0x0000000000001000
		name, _, _ := strings.Cut(strings.TrimPrefix(line, "p:"), " ")
		group, event, ok := strings.Cut(name, "/")
		if !ok {
			continue
		}
		g := ownedGroup.FindStringSubmatch(group)
		switch {
		case g == nil:
			continue
		case g[1] == "": // 前のバージョンの形
			if legacyEvent.MatchString(event) {
				out = append(out, name)
			}
		case g[1] == owner:
			continue
		default:
			e := timedEvent.FindStringSubmatch(event)
			if e == nil {
				continue
			}
			sec, err := strconv.ParseInt(e[1], 10, 64)
			if err == nil && !now.Before(time.Unix(sec, 0).Add(tracefsStaleAge)) {
				out = append(out, name)
			}
		}
	}
	return out
}
