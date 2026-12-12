"""関数の RET 命令の、関数の先頭からの位置をカンマ区切りで出す（go tool objdump を使う）。
使い方: python3 rets.py <バイナリ> <関数名の正規表現>
"""
import re, subprocess, sys
out = subprocess.run(["/usr/local/go/bin/go", "tool", "objdump", "-s", sys.argv[2], sys.argv[1]],
                     capture_output=True, text=True, check=True).stdout
start, offs = None, []
for line in out.splitlines():
    m = re.match(r"\s+\S+\s+0x([0-9a-f]+)\s+\S+\s+(\S+)", line)
    if not m:
        continue
    a = int(m.group(1), 16)
    start = a if start is None else start
    if m.group(2) == "RET":
        offs.append(a - start)
print(",".join(map(str, offs)))
