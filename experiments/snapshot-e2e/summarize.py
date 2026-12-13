"""results/<名前>/*.json から、記録 0016 の表を作る。  python3 -I summarize.py results/run1"""
import glob
import json
import os
import sys

d = sys.argv[1]
for f in sorted(glob.glob(os.path.join(d, "*.json"))):
    r = json.load(open(f))
    copy = sum(x["copy_sec"] for x in r["dumps"])
    dump = sum(x["dump_sec"] for x in r["dumps"])
    disk = sum(x["disk_bytes"] for x in r["dumps"]) / 1e6
    app = sum(x["apparent_bytes"] for x in r["dumps"]) / 1e6
    binb = sum(x["binary_bytes"] for x in r["dumps"]) / 1e6
    print(f"{os.path.basename(f)}: copy={r['copy']} paused={r['paused_sec']:.2f}s freeze={r['freeze_sec']*1000:.1f}ms "
          f"dump_total={dump:.2f}s copy_total={copy:.2f}s apparent={app:.0f}MB disk={disk:.0f}MB binaries={binb:.0f}MB")
    for x in r["dumps"]:
        print(f"  dump {x['component']}: {x['dump_sec']:.2f}s copy {x['copy_sec']:.2f}s "
              f"apparent {x['apparent_bytes']/1e6:.0f}MB disk {x['disk_bytes']/1e6:.0f}MB binary {x['binary_bytes']/1e6:.0f}MB")
    for o in r["opens"]:
        if o.get("error") and not o.get("goroutines"):
            print(f"  open {o['component']}: not opened ({o['error'].split(':')[-1].strip()[:60]})")
            continue
        print(f"  open {o['component']}: {o['open_sec']:.2f}s goroutines={o['goroutines']} ({o['goroutines_sec']:.2f}s) "
              f"found {o.get('found_function')} (goroutine {o.get('found_goroutine')}, {o.get('frames')} frames, "
              f"{o.get('values')} values, scanned {o['scanned']} in {o['scan_sec']:.1f}s)")
