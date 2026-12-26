package domain

import "fmt"

// このファイルは、コンポーネントのバージョンの組み合わせが、公式の version skew policy
// （https://kubernetes.io/releases/version-skew-policy/ ）の範囲に入るかを決める
// （docs/decisions/0036-dynamic-capabilities.md の「skew の知らせ」、#841）。外れても起動は止めず、知らせるだけにする。

// SkewLimit は、比べる相手とのマイナーバージョンの差の範囲。
type SkewLimit struct {
	// Below は、コンポーネントのバージョンがこれより古いときだけ、この範囲を使うこと。ゼロ値なら、どのバージョンにも使う。
	Below KubeVersion
	// MaxNewer と MaxOlder は、相手よりいくつまで新しくて、または古くてよいか。
	MaxNewer, MaxOlder int
}

// SkewRule は、コンポーネントの組1つの範囲。
type SkewRule struct {
	// Component は範囲を決めるコンポーネント、Reference は比べる相手。
	Component, Reference ComponentName
	// Limits は、使う順に並べた範囲。最初に Component のバージョンに当たるものを使う。
	Limits []SkewLimit
}

// SkewPolicy は、コンポーネントの組ごとの範囲。値は外側から渡す（docs/decisions/0036-dynamic-capabilities.md の「外部注入」）。
type SkewPolicy []SkewRule

// Validate は、範囲の形を確かめる。形が違えば ErrInvalidArgument を包んで返す。
func (p SkewPolicy) Validate() error {
	if len(p) == 0 {
		return fmt.Errorf("no version skew rule: %w", ErrInvalidArgument)
	}
	type pair struct{ component, reference ComponentName }
	seen := make(map[pair]bool, len(p))
	for i, r := range p {
		if err := r.validate(); err != nil {
			return fmt.Errorf("rules[%d] (%s and %s): %w", i, r.Component, r.Reference, err)
		}
		k := pair{r.Component, r.Reference}
		if seen[k] {
			return fmt.Errorf("rules[%d]: duplicate rule for %s and %s: %w", i, r.Component, r.Reference, ErrInvalidArgument)
		}
		seen[k] = true
	}
	return nil
}

func (r SkewRule) validate() error {
	switch {
	case r.Component == "" || r.Reference == "":
		return fmt.Errorf("component and reference are required: %w", ErrInvalidArgument)
	case r.Component == r.Reference:
		return fmt.Errorf("component and reference are the same: %w", ErrInvalidArgument)
	case len(r.Limits) == 0:
		return fmt.Errorf("no limit: %w", ErrInvalidArgument)
	}
	var previous KubeVersion
	for i, l := range r.Limits {
		last := i == len(r.Limits)-1
		switch {
		case l.MaxNewer < 0 || l.MaxOlder < 0:
			return fmt.Errorf("limits[%d]: the differences must not be negative: %w", i, ErrInvalidArgument)
		case last != (l.Below == KubeVersion{}):
			return fmt.Errorf("limits[%d]: write below in every limit except the last one: %w", i, ErrInvalidArgument)
		case !last && !previous.before(l.Below):
			return fmt.Errorf("limits[%d]: below %s is not newer than the one before it: %w", i, l.Below, ErrInvalidArgument)
		}
		previous = l.Below
	}
	return nil
}

// Components は、範囲に出てくるコンポーネント。
func (p SkewPolicy) Components() map[ComponentName]bool {
	out := make(map[ComponentName]bool, 2*len(p))
	for _, r := range p {
		out[r.Component], out[r.Reference] = true, true
	}
	return out
}

// limit は、コンポーネントのバージョンが v のときの範囲を返す。r は Validate を通っている前提。
func (r SkewRule) limit(v KubeVersion) SkewLimit {
	for _, l := range r.Limits {
		if l.Below == (KubeVersion{}) || v.before(l.Below) {
			return l
		}
	}
	return SkewLimit{}
}

// ComponentVersion は、比べるコンポーネントのバージョン。
type ComponentVersion struct {
	// Source は、ビルドに使う参照先を見分ける文字列（コミットなど）。空でなく、2つのコンポーネントで同じなら、
	// バージョンが分からなくても同じバージョンとみなす。
	Source string
	// Version は Kubernetes のバージョン。分からなければゼロ値で、理由を Unknown に書く。
	Version KubeVersion
	Unknown string
	// UnknownDetail は、Unknown の元の誤りの文。なければ空。
	UnknownDetail string
}

// SkewState は、組み合わせが範囲に入るか。
type SkewState string

const (
	// SkewWithin は、範囲に入ること。
	SkewWithin SkewState = "within"
	// SkewTooNew は、コンポーネントが範囲より新しいこと。
	SkewTooNew SkewState = "too-new"
	// SkewTooOld は、コンポーネントが範囲より古いこと。
	SkewTooOld SkewState = "too-old"
	// SkewUnknown は、どちらかのバージョンが分からず、比べられないこと。
	SkewUnknown SkewState = "unknown"
)

// SkewResult は、コンポーネントの組1つを比べた結果。
type SkewResult struct {
	Component, Reference               ComponentName
	ComponentVersion, ReferenceVersion ComponentVersion
	State                              SkewState
	// Limit は、比べた範囲。State が SkewUnknown のときと、バージョンが分からないまま同じとみなしたときはゼロ値。
	Limit SkewLimit
}

// Check は、versions のバージョンの組み合わせを、範囲の順に比べた結果を返す。versions にないコンポーネントの組は返さない。
// p は Validate を通っている前提。
func (p SkewPolicy) Check(versions map[ComponentName]ComponentVersion) []SkewResult {
	var out []SkewResult
	for _, r := range p {
		c, okC := versions[r.Component]
		ref, okR := versions[r.Reference]
		if !okC || !okR {
			continue
		}
		state, limit := r.compare(c, ref)
		out = append(out, SkewResult{
			Component: r.Component, Reference: r.Reference, ComponentVersion: c, ReferenceVersion: ref, State: state, Limit: limit,
		})
	}
	return out
}

func (r SkewRule) compare(c, ref ComponentVersion) (SkewState, SkewLimit) {
	if c.Version == (KubeVersion{}) || ref.Version == (KubeVersion{}) {
		if c.Source != "" && c.Source == ref.Source {
			return SkewWithin, SkewLimit{}
		}
		return SkewUnknown, SkewLimit{}
	}
	l := r.limit(c.Version)
	// メジャーバージョンが違えば、マイナーバージョンの差は意味を持たないので、範囲の外とする。
	sameMajor := c.Version.Major == ref.Version.Major
	newer := c.Version.Minor - ref.Version.Minor
	switch {
	case ref.Version.before(c.Version) && (!sameMajor || newer > l.MaxNewer):
		return SkewTooNew, l
	case c.Version.before(ref.Version) && (!sameMajor || -newer > l.MaxOlder):
		return SkewTooOld, l
	}
	return SkewWithin, l
}
