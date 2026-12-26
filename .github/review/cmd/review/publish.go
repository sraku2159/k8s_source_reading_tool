package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path"
	"slices"
	"strconv"
	"strings"

	"kaidoku-review/internal/record"
)

// api は、GitHub の REST API を呼び、応答を返す。in が nil でなければ JSON で送る。
type api func(method, path string, in any) ([]byte, error)

func gh(method, path string, in any) ([]byte, error) {
	cmd := exec.Command("gh", "api", "-X", method, path)
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return nil, err
		}
		cmd.Args = append(cmd.Args, "--input", "-")
		cmd.Stdin = bytes.NewReader(b)
	}
	return output(cmd)
}

// bot は、GITHUB_TOKEN で書いたコメントの書き手。
const bot = "github-actions[bot]"

// publish は、結果を PR のコメントに書く。レビューが最後まで動いていなければ、書いたうえでエラーを返す。
func publish(call api, repo, pr, commit, packed string) error {
	r, err := record.Unpack(packed)
	if err != nil {
		r = record.Review{Commit: commit, NotRun: []string{}, Runs: []record.Run{{Lens: "準備", Error: "レビューを始める前に止まりました。ジョブのログを見てください", Findings: []record.Finding{}}}}
	}
	r = record.Settle(r)
	last, lastErr := lastTuning(call, repo)
	open := 0
	if last.State == "open" {
		open = last.Number
	}
	if _, err := call("POST", "repos/"+repo+"/issues/"+pr+"/comments", map[string]string{"body": record.Comment(r, open)}); err != nil {
		return err
	}
	if lastErr == nil {
		lastErr = tune(call, repo, last)
	}
	if lastErr != nil {
		// 見直しの判定は次のレビューでもう一度行うので、レビューは失敗にしない。
		fmt.Printf("::warning::見直しの条件を確かめられませんでした: %s\n", strings.ReplaceAll(lastErr.Error(), "\n", " "))
	}
	for _, run := range r.Runs {
		if run.Error != "" {
			return errors.New("レビューは終わっていません: " + run.Error)
		}
	}
	return nil
}

type comment struct {
	Body        string `json:"body"`
	IssueURL    string `json:"issue_url"`
	Association string `json:"author_association"`
	User        struct {
		Login string `json:"login"`
	} `json:"user"`
}

type issue struct {
	Number  int    `json:"number"`
	State   string `json:"state"`
	Body    string `json:"body"`
	Created string `json:"created_at"`
	Updated string `json:"updated_at"`
	Merged  string `json:"merged_at"`
}

// tune は、前の見直し last からの記録を数え、始める条件に当てはまれば、見直しの Issue を1つ作る。last が開いていれば何もしない。
func tune(call api, repo string, last issue) error {
	if last.State == "open" {
		return nil
	}
	comments, err := pages[comment](call, "repos/"+repo+"/issues/comments?sort=created&direction=desc"+since(last.Created), 10, nil)
	if err != nil {
		return err
	}
	reviews, byPR, outcomes := collect(comments)
	misses, err := findMisses(call, repo, last.Created, byPR)
	if err != nil {
		return err
	}
	reasons := record.Reasons(misses, reviews, outcomes)
	fmt.Printf("見直しの条件: 記録 %d件、見逃し %d件、指摘の結果 %d件、始める理由 %q\n", len(reviews), len(misses), len(outcomes), reasons)
	if len(reasons) == 0 {
		return nil
	}
	for i, m := range misses {
		files, err := pages[struct{ Filename string }](call, fmt.Sprintf("repos/%s/pulls/%d/files?", repo, m.Fix), 3, nil)
		if err != nil {
			return err
		}
		for _, f := range files {
			if !strings.HasSuffix(f.Filename, "_test.go") {
				misses[i].Files = append(misses[i].Files, f.Filename)
			}
		}
	}
	_, err = call("POST", "repos/"+repo+"/issues", map[string]string{"title": "コードレビューの見直し", "body": record.TuningIssue(reasons, misses)})
	return err
}

func since(t string) string {
	if t == "" {
		return ""
	}
	return "&since=" + t
}

// lastTuning は、いちばん新しい見直しの Issue を返す。なければゼロ値。
func lastTuning(call api, repo string) (issue, error) {
	is, err := pages[issue](call, "repos/"+repo+"/issues?state=all&sort=created&direction=desc&creator="+strings.NewReplacer("[", "%5B", "]", "%5D").Replace(bot), 1, nil)
	if err != nil {
		return issue{}, err
	}
	for _, i := range is {
		if strings.Contains(i.Body, record.TuningMark) {
			return i, nil
		}
	}
	return issue{}, nil
}

// collect は、新しい順のコメントから、PR ごとの最新の記録と、書き込める人が付けた指摘の結果を、新しい順に集める。
// 結果は、そのコメントより前の、いちばん新しいレビューの指摘に付いたものとする（開き直すと、同じ PR をもう一度レビューする）。
// 記録は bot のコメントからだけ読む（公開のリポジトリでは、だれでもコメントを書ける）。
func collect(comments []comment) ([]record.Review, map[int]*record.Review, []record.Outcome) {
	var reviews []record.Review
	var outcomes []record.Outcome
	latest := map[int]*record.Review{}
	waiting := map[int]map[string]record.Outcome{} // PR ごとに、レビューのコメントをまだ見つけていない結果
	for _, c := range comments {
		pr, err := strconv.Atoi(path.Base(c.IssueURL))
		if err != nil {
			continue
		}
		if c.User.Login == bot {
			r, ok := record.Decode(c.Body)
			if !ok {
				continue
			}
			if latest[pr] == nil {
				latest[pr] = &r
				reviews = append(reviews, r)
			}
			for id, o := range waiting[pr] {
				if shown(r, id) {
					outcomes = append(outcomes, o)
				}
			}
			delete(waiting, pr)
			continue
		}
		if !slices.Contains([]string{"OWNER", "MEMBER", "COLLABORATOR"}, c.Association) {
			continue
		}
		for id, o := range record.Outcomes(c.Body) {
			if waiting[pr] == nil {
				waiting[pr] = map[string]record.Outcome{}
			}
			// 同じ指摘に何度も書いたら、新しいほうを使う。
			if waiting[pr][id] == "" {
				waiting[pr][id] = o
			}
		}
	}
	return reviews, latest, outcomes
}

func shown(r record.Review, id string) bool {
	return slices.ContainsFunc(r.Runs, func(run record.Run) bool {
		return slices.ContainsFunc(run.Findings, func(f record.Finding) bool { return f.ID == id && f.Shown })
	})
}

// findMisses は、from のあとにマージした PR のうち、本文に「元の PR」があるものを見逃しとして返す。
func findMisses(call api, repo, from string, byPR map[int]*record.Review) ([]record.Miss, error) {
	prs, err := pages(call, "repos/"+repo+"/pulls?state=closed&sort=updated&direction=desc", 5, func(p issue) bool { return p.Updated < from })
	if err != nil {
		return nil, err
	}
	var out []record.Miss
	for _, p := range prs {
		if p.Merged == "" || p.Merged < from {
			continue
		}
		for _, origin := range record.Origins(p.Body) {
			m := record.Miss{Origin: origin, Fix: p.Number, Review: byPR[origin]}
			if m.Review == nil {
				// 番号の書き誤りなどで読めないものは、記録のない見逃しとして扱う。
				m.Review, _ = reviewOf(call, repo, origin)
			}
			out = append(out, m)
		}
	}
	return out, nil
}

func reviewOf(call api, repo string, pr int) (*record.Review, error) {
	cs, err := pages[comment](call, fmt.Sprintf("repos/%s/issues/%d/comments?", repo, pr), 3, nil)
	if err != nil {
		return nil, err
	}
	for _, c := range slices.Backward(cs) {
		if c.User.Login == bot {
			if r, ok := record.Decode(c.Body); ok {
				return &r, nil
			}
		}
	}
	return nil, nil
}

// pages は、一覧を limit ページまで読む。stop が true を返したら、その前までで止める。
func pages[T any](call api, path string, limit int, stop func(T) bool) ([]T, error) {
	const size = 100
	var out []T
	for n := 1; n <= limit; n++ {
		b, err := call("GET", fmt.Sprintf("%s&per_page=%d&page=%d", path, size, n), nil)
		if err != nil {
			return nil, err
		}
		var page []T
		if err := json.Unmarshal(b, &page); err != nil {
			return nil, err
		}
		for _, v := range page {
			if stop != nil && stop(v) {
				return out, nil
			}
			out = append(out, v)
		}
		if len(page) < size {
			break
		}
	}
	return out, nil
}
