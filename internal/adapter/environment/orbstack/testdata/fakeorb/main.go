// fakeorb は、orbstack のテストが本物の orb の代わりに動かす偽物。テストが go build して使う（orbstack_test.go）。
//
// KAIDOKU_FAKE_ORB_DIR/state にマシンの記録（1台）を JSON で持ち、KAIDOKU_FAKE_ORB_DIR/calls に呼ばれた引数を
// 1行ずつ足す。`orb run` のコマンドはこのマシンでそのまま実行する。root での実行（setup.sh）だけは記録して実行しない。
// KAIDOKU_FAKE_ORB_VERSION は `orb version` が返す版。テストが状態を書くための `x-state` を持つ。
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

const machine = "kaidoku-test"

func main() {
	os.Exit(fakeOrb(os.Getenv("KAIDOKU_FAKE_ORB_DIR"), os.Args[1:]))
}

func fakeOrb(dir string, args []string) int {
	if line, err := json.Marshal(args); err == nil {
		f, err := os.OpenFile(filepath.Join(dir, "calls"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err == nil {
			fmt.Fprintln(f, string(line))
			f.Close()
		}
	}
	state := filepath.Join(dir, "state")
	fail := func(format string, a ...any) int {
		fmt.Fprintf(os.Stderr, format+"\n", a...)
		return 1
	}
	if len(args) == 0 {
		return fail("fake orb: no command")
	}
	switch args[0] {
	case "version":
		fmt.Printf("Version: %s (0)\nCommit: fake\n", os.Getenv("KAIDOKU_FAKE_ORB_VERSION"))
	case "list":
		b, err := os.ReadFile(state)
		if errors.Is(err, os.ErrNotExist) {
			fmt.Println("[]")
			return 0
		}
		fmt.Printf("[%s]\n", b)
	case "create":
		var cpus, mem int
		rest := args[1:]
		for len(rest) > 2 {
			switch rest[0] {
			case "--cpus":
				fmt.Sscan(rest[1], &cpus)
			case "--memory":
				fmt.Sscan(rest[1], &mem)
			default:
				return fail("fake orb: unknown flag %q", rest[0])
			}
			rest = rest[2:]
		}
		if len(rest) != 2 || rest[1] != machine {
			return fail("fake orb: create %q", rest)
		}
		_, version, _ := strings.Cut(rest[0], ":")
		if err := os.WriteFile(state, fakeRecord("running", version, cpus, mem), 0o644); err != nil {
			return fail("%v", err)
		}
	case "start":
		b, err := os.ReadFile(state)
		if err != nil {
			return fail("machine not found")
		}
		var rec map[string]any
		_ = json.Unmarshal(b, &rec)
		rec["state"] = "running"
		b, _ = json.Marshal(rec)
		if err := os.WriteFile(state, b, 0o644); err != nil {
			return fail("%v", err)
		}
	case "delete":
		if err := os.Remove(state); err != nil {
			return fail("machine not found")
		}
	case "run":
		return fakeRun(args[1:])
	case "x-state":
		// x-state <state> <version> <cpus> <memory>
		if len(args) != 5 {
			return fail("fake orb: x-state <state> <version> <cpus> <memory>")
		}
		cpus, _ := strconv.Atoi(args[3])
		mem, _ := strconv.Atoi(args[4])
		if err := os.WriteFile(state, fakeRecord(args[1], args[2], cpus, mem), 0o644); err != nil {
			return fail("%v", err)
		}
	default:
		return fail("fake orb: unknown command %q", args[0])
	}
	return 0
}

func fakeRecord(state, version string, cpus, mem int) []byte {
	b, _ := json.Marshal(map[string]any{
		"name":       machine,
		"image":      map[string]any{"distro": "ubuntu", "version": version},
		"config":     map[string]any{"cpu_limit": cpus, "memory_limit_mib": mem},
		"os_release": map[string]any{"version_id": map[string]string{"noble": "24.04", "jammy": "22.04"}[version]},
		"state":      state,
	})
	return b
}

// fakeRun は `orb run` を、このマシンでそのまま実行する。root での実行（setup.sh）は実行しない。
func fakeRun(args []string) int {
	var dir string
	for len(args) > 0 && strings.HasPrefix(args[0], "-") {
		switch args[0] {
		case "-m":
		case "-w":
			dir = args[1]
		case "-u":
			if args[1] == "root" {
				return 0
			}
		}
		args = args[2:]
	}
	if len(args) == 0 {
		return 1
	}
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Dir = dir
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	err := cmd.Run()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode()
	}
	if err != nil {
		// 見つからないコマンドは、シェルと同じく 127 で終わる（env が返すのも 127）。
		fmt.Fprintln(os.Stderr, err)
		return 127
	}
	return 0
}
