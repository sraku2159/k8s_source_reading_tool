#!/usr/bin/env python3
"""決まった名前の Deployment を送り、Pod 3つが割り当てられるまでの秒数を出す（届かなければ null）。
使い方: python3 -I send.py <トークンのファイル> <Deployment の雛形> <名前>
../breakpoint-lease/dlvdrive.py の Kube を使う。送り直しを比べるため、名前を決められるようにしたもの。
"""
import importlib.util
import json
import os
import sys
import time

here = os.path.dirname(os.path.abspath(__file__))
spec = importlib.util.spec_from_file_location("dlvdrive", os.path.join(here, "..", "breakpoint-lease", "dlvdrive.py"))
d = importlib.util.module_from_spec(spec)
spec.loader.exec_module(d)
k = d.Kube(open(sys.argv[1]).read().strip())
name = sys.argv[3]
t0 = time.time()
k.create_deploy(name, json.load(open(sys.argv[2])))
out = "null"
while time.time() - t0 < 120:
    try:
        if k.bound(name)[1] >= 3:
            out = str(round(time.time() - t0, 2))
            break
    except Exception:
        pass
    time.sleep(0.2)
k.delete_deploy(name)
print(out)
