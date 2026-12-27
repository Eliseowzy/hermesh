#!/usr/bin/env python3
"""Judges every run in a folder, several at once, and prints what the schemes did: a script at a time, then a network at a time.

    python3 bench/weaknet/table.py <programs folder> <runs folder> [folder for pictures]

Times are seconds, the mean over the runs. What was not to be seen before the next change counts as the whole wait, and is marked:
"8.0!2" has two such misses in it. "key" is what is typed, letter by letter. "age" is how old the picture is while it moves, in ms.
"""
import collections, glob, json, os, subprocess, sys
from concurrent.futures import ThreadPoolExecutor

bin_, runs = sys.argv[1:3]
shots = sys.argv[3:4]
for s in shots:
    os.makedirs(s, exist_ok=True)


def judge(rec):
    keep = rec[:-4] + ".json"
    if not os.path.exists(keep):
        p = subprocess.run([bin_ + "/judge", bin_ + "/pictures", rec, os.path.basename(rec).split(".")[0]] + shots, capture_output=True, text=True)
        if p.returncode:
            return {"run": os.path.basename(rec)[:-4], "failed": p.stderr[-300:]}
        open(keep, "w").write(p.stdout)
    return json.loads(open(keep).read())


with ThreadPoolExecutor(5) as ex:
    all_ = list(ex.map(judge, sorted(glob.glob(runs + "/*.rec"))))
WAIT = {"open": 8, "switch": 8, "back": 6, "jump": 5, "stop": 5}
by = collections.defaultdict(list)
for r in all_:
    if "failed" in r:
        print("FAILED", r)
        continue
    script, scheme, net, _ = r["run"].split(".")
    if script == "read":  # the zoomed part's text, the whole page's, and the whole page sharp
        for w in WAIT:
            for k in ["near_read", "read", "clear"]:
                v = r[w][k]
                r["events"].append({"name": w + {"near_read": "", "read": ", all", "clear": ", sharp"}[k], **({"wait": WAIT[w]} if v is None else {"s": v})})
    by[script, net, scheme].append(r)

# What a tap takes to reach the computer (link_test.go: the delay, and the jitter), before anything can happen there.
UP = {"edge-100k": 250, "poor-300k": 150, "train-800k": 80, "weak-1M": 50, "far-5M": 120, "jitter-5M": 160, "ocean-1M": 210, "good-10M": 20}
ORDER = ["now", "fixed", "h264", "av1", "h264-focus", "av1-focus", "h264-focus-ahead", "h264-focus-ahead3", "flow", "h264-text", "flow-text", "av1-text"]
for script in ["read", "desk", "shell", "web", "realdesk", "realshell", "realweb"]:
    names = list(dict.fromkeys(e["name"] for k in by if k[0] == script for r in by[k] for e in r["events"]))
    if script == "read":
        names = [n for n in names if n.split(",")[0] in ("open", "switch", "back", "stop")]
    for net in UP:
        rows = sorted((k[2] for k in by if k[:2] == (script, net)), key=ORDER.index)
        if not rows:
            continue
        print(f"\n{script}, {net} (and {UP[net]} ms before it, for the tap to get there)\n{'':11}" + "".join(f"{n:>14}" for n in names) + f"{'missed':>9}{'age p50':>9}{'p95':>7}{'KB':>6}")
        for s in rows:
            rs, cells, missed, total = by[script, net, s], "", 0, 0
            for n in names:
                es = [e for r in rs for e in r["events"] if e["name"] == n]
                miss = sum("wait" in e for e in es)
                missed, total = missed + miss, total + len(es)
                cells += f"{sum(e.get('s', e.get('wait')) for e in es) / len(es):.2f}{'!%d' % miss if miss else ''}".rjust(14)
            avg = lambda f: sum(map(f, rs)) / len(rs)
            print(f"{s:11}{cells}{missed:>5}/{total:<3}{avg(lambda r: r['scroll']['age_p50']):>9.0f}{avg(lambda r: r['scroll']['age_p95']):>7.0f}{avg(lambda r: r['carried_kb']):>6.0f}")
