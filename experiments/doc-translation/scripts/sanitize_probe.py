"""claude -p --output-format stream-json --verbose の出力から、隔離の確かめに使う項目だけを残す。

アカウントの情報、session_id、uuid、作業ディレクトリのパス、返事の本文以外のメッセージは残さない。
利用者が入れたプラグインとエージェントは名前を残さず、数だけを残す（Claude Code に組み込みの cc-plugin-* は名前を残す）。

    python3 -I scripts/sanitize_probe.py <raw.jsonl> > results/isolation/<name>.json
"""

import json
import sys

INIT_KEYS = ["claude_code_version", "model", "tools", "mcp_servers", "skills", "slash_commands", "output_style"]
USAGE_KEYS = ["input_tokens", "cache_creation_input_tokens", "cache_read_input_tokens", "output_tokens"]


def main():
    out = {}
    with open(sys.argv[1], encoding="utf-8") as fh:
        for line in fh:
            line = line.strip()
            if not line.startswith("{"):
                continue
            e = json.loads(line)
            if e.get("type") == "system" and e.get("subtype") == "init":
                init = {k: e.get(k) for k in INIT_KEYS}
                names = [p.get("name") if isinstance(p, dict) else p for p in e.get("plugins") or []]
                init["pluginsCount"] = len(names)
                init["builtInPlugins"] = [n for n in names if str(n).startswith("cc-plugin-")]
                init["agentsCount"] = len(e.get("agents") or [])
                out["init"] = init
            elif e.get("type") == "result":
                u = e.get("usage") or {}
                usage = {k: u.get(k) for k in USAGE_KEYS}
                usage["inputTotal"] = sum(u.get(k) or 0 for k in USAGE_KEYS[:3])
                out["result"] = {
                    "subtype": e.get("subtype"),
                    "num_turns": e.get("num_turns"),
                    "total_cost_usd": e.get("total_cost_usd"),
                    "usage": usage,
                    "result": e.get("result"),
                    "structured_output": e.get("structured_output"),
                }
    json.dump(out, sys.stdout, ensure_ascii=False, indent=2)
    sys.stdout.write("\n")


if __name__ == "__main__":
    main()
