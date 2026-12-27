#!/usr/bin/env python3
"""Compares folders of judged runs (table.py makes the .json files) over the recorded apps, on the networks, scripts and seeds that all of them have.

    python3 bench/weaknet/compare.py <folder>[:scheme] <folder>[:scheme] ...      the scheme is flow unless said

A folder used twice mixes old runs in: give every experiment a new one. For each: actions whose result was not seen before the next
change; what is typed, the median and the slowest tenth, s; everything else, mean, s; the opening, what is looked at and all of it, mean, s;
the picture's age while it moves, ms; KB carried.
"""
import collections, glob, json, os, sys

NET = ["edge-100k", "poor-300k", "train-800k", "weak-1M", "far-5M", "jitter-5M", "ocean-1M", "good-10M", "home-200M"]
time = lambda e: e.get("s", e.get("wait"))
mean = lambda x: sum(x) / max(len(x), 1)
at = lambda x, p: sorted(x)[min(len(x) - 1, int(len(x) * p))] if x else 0

sets = {}
for a in sys.argv[1:]:
    folder, _, scheme = a.partition(":")
    sets[a] = {tuple(p[:1] + p[2:4]): f for f in glob.glob(folder + "/real*.json") for p in [os.path.basename(f).split(".")] if p[1] == (scheme or "flow")}
common = set.intersection(*(set(s) for s in sets.values()))
print(f"{'':11}{'':28}missed   key   p90 other   open/all     age   KB")
for net in NET:
    runs = [k for k in common if k[1] == net]
    for a, s in sets.items() if runs else ():
        rs = [json.load(open(s[k])) for k in runs]
        ev = [e for r in rs for e in r["events"]]
        of = collections.defaultdict(list)
        for e in ev:
            of["key" if e["name"] == "key" else "other"].append(time(e))
            of[e["name"] + "!"].append(time(e))
        print(f"{net:11}{a[-27:]:28}{sum('wait' in e for e in ev):>3}/{len(ev):<4}{at(of['key'], .5):>5.2f}{at(of['key'], .9):>6.2f}{mean(of['other']):>6.2f}{mean(of['open!']):>7.2f}/{mean(of['open, all!']):.2f}"
              f"{mean([r['scroll']['age_p50'] for r in rs]):>7.0f}{mean([r['carried_kb'] for r in rs]):>6.0f}")
