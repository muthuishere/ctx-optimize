#!/usr/bin/env python3
"""Assertion helpers for e2e/copilot/run.sh (stdlib only; never prints a secret or image bytes).
  get REQ FIELD            a field of the final request of the run: the one that carries the tool result the model saw
  dims REQ                 WxH of the first image block the model received ("none" if there was no image)
  ntools REQ               number of tools the host offered the model in its first tool-bearing request
  rows NDJSON k=v ...      how many compress.ndjson rows match every key=value
  rowfield NDJSON k=v ... FIELD   FIELD of the last matching row ("" if none)"""
import json, sys


def lines(path):
    try:
        return [json.loads(l) for l in open(path) if l.strip()]
    except OSError:
        return []


def final(path):
    got = [r for r in lines(path) if "tool_result_bytes" in r]
    return got[-1] if got else {}


def match(row, kv):
    return all(str(row.get(k)) == v for k, v in kv)


def kvs(args):
    return [tuple(a.split("=", 1)) for a in args]


cmd = sys.argv[1]
if cmd == "get":
    v = final(sys.argv[2]).get(sys.argv[3], "")
    print(json.dumps(v) if isinstance(v, (list, dict)) else v)
elif cmd == "dims":
    for b in final(sys.argv[2]).get("tool_result_blocks") or []:
        if b.get("type") == "image" and b.get("dims"):
            print("%dx%d" % tuple(b["dims"]))
            break
    else:
        print("none")
elif cmd == "ntools":
    got = [r for r in lines(sys.argv[2]) if r.get("has_tools")]
    print(got[0].get("n_tools", 0) if got else 0)
elif cmd == "rows":
    print(sum(1 for r in lines(sys.argv[2]) if match(r, kvs(sys.argv[3:]))))
elif cmd == "rowfield":
    kv = kvs(sys.argv[3:-1])
    hits = [r for r in lines(sys.argv[2]) if match(r, kv)]
    print(hits[-1].get(sys.argv[-1], "") if hits else "")
else:
    sys.exit("unknown command " + cmd)
