#!/usr/bin/env python3
"""Deployment を1つ送り、Pod 3つが Node に割り当てられるまでの秒数を出す（届かなければ null）。"""
import importlib.util
import json
import os
import sys
import time

here = os.path.dirname(os.path.abspath(__file__))
spec = importlib.util.spec_from_file_location("dlvdrive", os.path.join(here, "dlvdrive.py"))
d = importlib.util.module_from_spec(spec)
spec.loader.exec_module(d)
k = d.Kube(open(sys.argv[1]).read().strip())
name = f"chk{int(time.time())}"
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
