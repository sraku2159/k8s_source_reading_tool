package helpparse

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// section は pflag の FlagUsagesWrapped（cols=0）と同じ形で1つのセクションを組み立てる。
// 説明文の開始の列は、最も長い「名前と型」の長さに3を足した位置で、説明文の中の改行のあとも同じ列まで字下げする。
func section(name string, rows [][2]string) string {
	maxp := 0
	for _, r := range rows {
		if len(r[0]) > maxp {
			maxp = len(r[0])
		}
	}
	var b strings.Builder
	b.WriteString("\n" + name + " flags:\n\n")
	for _, r := range rows {
		usage := strings.ReplaceAll(r[1], "\n", "\n"+strings.Repeat(" ", maxp+3))
		b.WriteString(r[0] + " " + strings.Repeat(" ", maxp+1-len(r[0])) + " " + usage + "\n")
	}
	return b.String()
}

var sample = "The long description.\n\nUsage:\n  kube-x [flags]\n" +
	section("Generic", [][2]string{
		{"      --advertise-address ip", "The IP address. If blank, the --bind-address will be used."},
		{"      --emulated-version strings", "The versions.\nIf set, emulate.\n\nAfter a blank line."},
		{"      --enable-thing", "If true, enable. (default true)"},
		{"      --mode string", "The mode. (default \"auto\")"},
		{"      --old-flag strings", "Old flag. (default [a,b]) (DEPRECATED: Use --new-flag instead.)"},
	}) +
	section("Global", [][2]string{
		{"  -h, --help", "help for kube-x"},
		{"      --version version[=true]", "--version prints version information and quits"},
	})

func TestParseSample(t *testing.T) {
	flags, err := Parse(strings.NewReader(sample))
	if err != nil {
		t.Fatal(err)
	}
	want := []Flag{
		{Section: "Generic", Name: "advertise-address", Type: "ip", Usage: "The IP address. If blank, the --bind-address will be used."},
		{Section: "Generic", Name: "emulated-version", Type: "strings", Usage: "The versions.\nIf set, emulate.\n\nAfter a blank line."},
		{Section: "Generic", Name: "enable-thing", Usage: "If true, enable.", Default: "true", HasDefault: true},
		{Section: "Generic", Name: "mode", Type: "string", Usage: "The mode.", Default: `"auto"`, HasDefault: true},
		{Section: "Generic", Name: "old-flag", Type: "strings", Usage: "Old flag.", Default: "[a,b]", HasDefault: true, Deprecated: "Use --new-flag instead."},
		{Section: "Global", Name: "help", Shorthand: "h", Usage: "help for kube-x"},
		{Section: "Global", Name: "version", Type: "version[=true]", Usage: "--version prints version information and quits"},
	}
	if len(flags) != len(want) {
		t.Fatalf("got %d flags, want %d: %+v", len(flags), len(want), flags)
	}
	for i := range want {
		if flags[i] != want[i] {
			t.Errorf("flag %d:\n got  %+v\n want %+v", i, flags[i], want[i])
		}
	}
}

// v1.36.0 の実際の --help を解析し、フラグの数と代表的な説明文を確かめる。
func TestParseRealHelp(t *testing.T) {
	for _, file := range []string{"kube-apiserver.txt", "kube-controller-manager.txt", "kube-scheduler.txt"} {
		c := struct{ file string }{file}
		path := filepath.Join("..", "testdata", "help", c.file)
		f, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		flags, err := Parse(f)
		f.Close()
		if err != nil {
			t.Fatalf("%s: %v", c.file, err)
		}
		raw, _ := os.ReadFile(path)
		// フラグの始まりの行の数と、解析したフラグの数が一致すること。
		starts := 0
		for _, line := range strings.Split(string(raw), "\n") {
			if flagStart.MatchString(line) {
				starts++
			}
		}
		if len(flags) != starts {
			t.Errorf("%s: parsed %d flags, but %d flag lines", c.file, len(flags), starts)
		}
		for _, fl := range flags {
			// 説明文の末尾の空白は原文のまま残る（例: --unhealthy-zone-threshold）。先頭に空白があれば列の位置を誤っている。
			if strings.HasPrefix(fl.Usage, " ") {
				t.Errorf("%s --%s: usage starts with a space: %q", c.file, fl.Name, fl.Usage)
			}
			if strings.Contains(fl.Usage, "(DEPRECATED: ") && fl.Deprecated == "" && !strings.HasPrefix(fl.Usage, "DEPRECATED") {
				t.Errorf("%s --%s: deprecated suffix left in usage", c.file, fl.Name)
			}
		}
	}
}

func TestParseRealHelpKnownFlags(t *testing.T) {
	f, err := os.Open(filepath.Join("..", "testdata", "help", "kube-apiserver.txt"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	flags, err := Parse(f)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]Flag{}
	for _, fl := range flags {
		byName[fl.Name] = fl
	}
	ac := byName["admission-control"]
	if ac.Deprecated != "Use --enable-admission-plugins or --disable-admission-plugins instead. Will be removed in a future version." {
		t.Errorf("admission-control deprecated = %q", ac.Deprecated)
	}
	np := byName["service-node-port-range"]
	if np.Default != "30000-32767" || !strings.HasSuffix(np.Usage, "Inclusive at both ends of the range.") {
		t.Errorf("service-node-port-range = %+v", np)
	}
	ev := byName["emulated-version"]
	if !strings.Contains(ev.Usage, "Options are: kube=1.33..1.36(default:1.36)\n") || ev.HasDefault {
		t.Errorf("emulated-version = %+v", ev)
	}
	fg := byName["feature-gates"]
	if !strings.Contains(fg.Usage, "Options are:\nkube:APIResponseCompression=true|false (BETA - default=true)\n") {
		t.Errorf("feature-gates usage does not keep the list: %.300q", fg.Usage)
	}
}
