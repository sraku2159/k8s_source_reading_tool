package procsys

import (
	"fmt"
	"path"
	"regexp"
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// root は、sysctl のファイルの置き場所。
const root = "/proc/sys"

// namePattern は、sysctl の名前の形（net.ipv4.conf.all.route_localnet）。「/」と「..」を通さない。
var namePattern = regexp.MustCompile(`^[A-Za-z0-9_-]+(\.[A-Za-z0-9_-]+)+$`)

// Path は、sysctl の名前から、そのファイルのパスを返す。名前の形が違えば domain.ErrInvalidArgument を包んだエラーを返す。
func Path(name string) (string, error) {
	if !namePattern.MatchString(name) {
		return "", fmt.Errorf("procsys: %q is not the name of a sysctl: %w", name, domain.ErrInvalidArgument)
	}
	return path.Join(root, strings.ReplaceAll(name, ".", "/")), nil
}
