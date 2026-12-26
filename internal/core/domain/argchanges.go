package domain

import (
	"fmt"
	"slices"
	"strings"
)

// ArgChanges は、コンポーネントの定義の起動の引数（ComponentDefinition.Args）に加える変更と、渡す環境変数。参照先のバージョンにない
// 起動オプションを外したり、要る起動オプションを足したりするのに使う（docs/decisions/0036-dynamic-capabilities.md の
// 「合わせて起動」）。ゼロ値は、定義の引数をそのまま渡すこと。
type ArgChanges struct {
	// Remove は、外す起動オプションの名前（先頭の -- は付けない）。定義にない名前は何も外さない。
	Remove []string
	// Add は、定義の引数の後ろに足す引数（例: --storage-backend=etcd3）。定義と同じくひな形で書ける。使う人が指定した
	// 設定値（Settings）はさらに後ろに付くので、設定値のほうが勝つ。
	Add []string
	// Env は、渡す環境変数（NAME=value）。値はそのまま渡す。実装を動かしているプロセスの環境変数に足し、同じ名前なら置き換える。
	Env []string
}

// Validate は、変更の形を確かめる。形が違えば ErrInvalidArgument を包んだ error を返す。
func (c ArgChanges) Validate() error {
	for _, name := range c.Remove {
		if name == "" || strings.HasPrefix(name, "-") || strings.ContainsAny(name, "= \t\n") {
			return fmt.Errorf("argument to remove %q is not a flag name: %w", name, ErrInvalidArgument)
		}
	}
	for _, arg := range c.Add {
		if _, ok := FlagName(arg); !ok {
			return fmt.Errorf("argument to add %q does not start with --name: %w", arg, ErrInvalidArgument)
		}
	}
	for _, entry := range c.Env {
		if err := validateEnv(entry); err != nil {
			return err
		}
	}
	return nil
}

// Apply は、args に Remove と Add の変更を加えた新しい並びを返す。args は書き換えない。値を別の引数で渡す形（--name value）は
// 見分けられないので、定義の引数は --name=value の形で書く。
func (c ArgChanges) Apply(args []string) []string {
	out := make([]string, 0, len(args)+len(c.Add))
	for _, arg := range args {
		if name, ok := FlagName(arg); ok && slices.Contains(c.Remove, name) {
			continue
		}
		out = append(out, arg)
	}
	return append(out, c.Add...)
}

// Clone は、c と中身を共有しないコピーを返す。
func (c ArgChanges) Clone() ArgChanges {
	return ArgChanges{Remove: slices.Clone(c.Remove), Add: slices.Clone(c.Add), Env: slices.Clone(c.Env)}
}

// FlagName は、引数 arg（--name か --name=value）の起動オプションの名前を返す。その形でなければ false を返す。
func FlagName(arg string) (string, bool) {
	rest, ok := strings.CutPrefix(arg, "--")
	if !ok {
		return "", false
	}
	name, _, _ := strings.Cut(rest, "=")
	return name, name != ""
}
