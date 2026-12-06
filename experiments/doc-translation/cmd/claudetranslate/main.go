// claudetranslate は、訳す単位を Claude Code の非対話モード（claude -p）で訳し、訳文と計測した値を書き出す。
//
//	go run ./cmd/claudetranslate -model haiku -out results/claude-haiku
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/sraku2159/k8s_source_reading_tool/experiments/doc-translation/claudecli"
	"github.com/sraku2159/k8s_source_reading_tool/experiments/doc-translation/glossary"
	"github.com/sraku2159/k8s_source_reading_tool/experiments/doc-translation/units"
)

type usage struct {
	InputTokens              int64 `json:"input_tokens"`
	CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
	CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
	OutputTokens             int64 `json:"output_tokens"`
}

type batchRecord struct {
	Index    int              `json:"index"`
	Items    int              `json:"items"`
	Chars    int              `json:"chars"`
	Attempts int              `json:"attempts"`
	Error    string           `json:"error,omitempty"`
	Result   claudecli.Result `json:"result"`
}

type runRecord struct {
	Model                    string  `json:"model"`
	ClaudeVersion            string  `json:"claudeVersion"`
	Units                    int     `json:"units"`
	Chars                    int     `json:"chars"`
	Batches                  int     `json:"batches"`
	Calls                    int     `json:"calls"`
	FailedBatches            int     `json:"failedBatches"`
	Concurrency              int     `json:"concurrency"`
	WallMs                   int64   `json:"wallMs"`
	SumDurationMs            int64   `json:"sumDurationMs"`
	SumDurationAPIMs         int64   `json:"sumDurationApiMs"`
	TotalCostUSD             float64 `json:"totalCostUSD"`
	InputTokens              int64   `json:"inputTokens"`
	CacheCreationInputTokens int64   `json:"cacheCreationInputTokens"`
	CacheReadInputTokens     int64   `json:"cacheReadInputTokens"`
	OutputTokens             int64   `json:"outputTokens"`
	MaxRSSBytes              int64   `json:"maxRSSBytes"`
}

func main() {
	unitsPath := flag.String("units", "results/units.json", "訳す単位の JSON")
	model := flag.String("model", "haiku", "claude の --model に渡すモデル")
	outDir := flag.String("out", "", "出力先のディレクトリ")
	promptPath := flag.String("prompt", "prompt/system.md", "指示文の雛形")
	maxChars := flag.Int("max-chars", 6000, "1回の呼び出しで訳す英語の文字数の上限")
	maxItems := flag.Int("max-items", 25, "1回の呼び出しで訳す件数の上限")
	concurrency := flag.Int("concurrency", 3, "同時に動かす claude の数")
	idsFile := flag.String("ids", "", "訳す Unit の ID を1行に1つ書いたファイル（空ならすべて）")
	claudePath := flag.String("claude", "claude", "claude のパス")
	flag.Parse()
	if *outDir == "" {
		log.Fatal("-out is required")
	}

	var us []units.Unit
	if err := units.ReadJSON(*unitsPath, &us); err != nil {
		log.Fatal(err)
	}
	if *idsFile != "" {
		b, err := os.ReadFile(*idsFile)
		if err != nil {
			log.Fatal(err)
		}
		want := map[string]bool{}
		for _, l := range strings.Fields(string(b)) {
			want[l] = true
		}
		var sel []units.Unit
		for _, u := range us {
			if want[u.ID] {
				sel = append(sel, u)
			}
		}
		us = sel
	}

	g, err := glossary.Default()
	if err != nil {
		log.Fatal(err)
	}
	tmpl, err := os.ReadFile(*promptPath)
	if err != nil {
		log.Fatal(err)
	}
	// claude はリポジトリの外の空のディレクトリで動かす。作業ディレクトリの CLAUDE.md や .claude/ を読ませないため。
	workDir, err := os.MkdirTemp("", "doc-translation-claude-")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(workDir)
	promptFile := filepath.Join(workDir, "..", filepath.Base(workDir)+"-system.md")
	if err := os.WriteFile(promptFile, []byte(claudecli.SystemPrompt(string(tmpl), g)), 0o600); err != nil {
		log.Fatal(err)
	}
	defer os.Remove(promptFile)

	version, _ := exec.Command(*claudePath, "--version").Output()
	if err := os.MkdirAll(filepath.Join(*outDir, "batches"), 0o755); err != nil {
		log.Fatal(err)
	}

	batches := units.Batches(us, *maxChars, *maxItems)
	records := make([]batchRecord, len(batches))
	translations := make([][]units.Translation, len(batches))
	sem := make(chan struct{}, *concurrency)
	var wg sync.WaitGroup
	start := time.Now()
	for i, b := range batches {
		wg.Add(1)
		go func(i int, b []units.Unit) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			in := claudecli.NewInput(b)
			rec := batchRecord{Index: i, Items: len(b), Chars: units.Chars(b)}
			// 失敗したら1回だけやり直す。
			for attempt := 1; attempt <= 2; attempt++ {
				rec.Attempts = attempt
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
				r, raw, err := claudecli.Run(ctx, *claudePath, workDir, *model, promptFile, in)
				cancel()
				rec.Result = r
				if err == nil && r.StructuredOutput != nil {
					err = claudecli.Validate(in, r.StructuredOutput.Translations)
				}
				if err == nil {
					rec.Error = ""
					translations[i] = r.StructuredOutput.Translations
					break
				}
				rec.Error = err.Error()
				log.Printf("batch %d attempt %d: %v (raw %d bytes)", i, attempt, err, len(raw))
			}
			records[i] = rec
			log.Printf("batch %d: items=%d chars=%d attempts=%d %dms $%.4f", i, rec.Items, rec.Chars, rec.Attempts, rec.Result.DurationMs, rec.Result.TotalCostUSD)
		}(i, b)
	}
	wg.Wait()
	wall := time.Since(start)

	run := runRecord{
		Model: *model, ClaudeVersion: strings.TrimSpace(string(version)), Units: len(us), Chars: units.Chars(us),
		Batches: len(batches), Concurrency: *concurrency, WallMs: wall.Milliseconds(),
	}
	set := units.TranslationSet{Method: "claude -p --model " + *model}
	for i, rec := range records {
		run.Calls += rec.Attempts
		if rec.Error != "" {
			run.FailedBatches++
		}
		// 失敗してやり直した呼び出しの分は、最後の呼び出しの値しか残らない。やり直しがあったときは記録に書く。
		r := rec.Result
		run.SumDurationMs += r.DurationMs
		run.SumDurationAPIMs += r.DurationAPIMs
		run.TotalCostUSD += r.TotalCostUSD
		if r.MaxRSS > run.MaxRSSBytes {
			run.MaxRSSBytes = r.MaxRSS
		}
		var u usage
		if len(r.Usage) > 0 {
			_ = json.Unmarshal(r.Usage, &u)
		}
		run.InputTokens += u.InputTokens
		run.CacheCreationInputTokens += u.CacheCreationInputTokens
		run.CacheReadInputTokens += u.CacheReadInputTokens
		run.OutputTokens += u.OutputTokens
		set.Items = append(set.Items, translations[i]...)
		rec.Result.Result = truncate(rec.Result.Result, 500)
		if err := units.WriteJSON(filepath.Join(*outDir, "batches", fmt.Sprintf("%02d.json", i)), rec); err != nil {
			log.Fatal(err)
		}
	}
	if err := units.WriteJSON(filepath.Join(*outDir, "translations.json"), set); err != nil {
		log.Fatal(err)
	}
	if err := units.WriteJSON(filepath.Join(*outDir, "run.json"), run); err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%+v\n", run)
}

func truncate(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "…"
}
