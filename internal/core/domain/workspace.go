package domain

import (
	"strings"
)

// WorkspaceModules は、go.work（中身 work）の use に書かれたモジュールのディレクトリを、リポジトリからの相対パスで書かれた順に返す。
// リポジトリの直下のモジュール（use .）は空の文字列にし、リポジトリの外を指すものは除く。go.work の書き方は
// https://go.dev/ref/mod#go-work-file にある。
func WorkspaceModules(work []byte) []string {
	var dirs []string
	inUse := false
	for line := range strings.Lines(string(work)) {
		line, _, _ = strings.Cut(line, "//")
		fields := strings.Fields(line)
		switch {
		case len(fields) == 0:
			continue
		case fields[0] == ")":
			inUse = false
			continue
		case fields[0] == "use":
			fields = fields[1:]
			if len(fields) == 1 && fields[0] == "(" {
				inUse = true
				continue
			}
		case !inUse:
			continue
		}
		if len(fields) != 1 {
			continue
		}
		if dir, err := CleanRepoDir(strings.Trim(fields[0], "\"`")); err == nil {
			dirs = append(dirs, dir)
		}
	}
	return dirs
}
