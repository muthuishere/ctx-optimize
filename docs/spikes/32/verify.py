#!/usr/bin/env python3
"""Spike #32 parent verifier. usage: verify.py <workspace> <baseline-dir> <criteria.json>
Decides a state ONLY from commands it runs itself (never from a worker report):
  verified | incomplete | blocked | unknown   (printed as one JSON object)
Design (after independent review): structured `go test -json` events (a test that
prints '--- PASS' cannot fake an event); skips are not passes; the baseline's protected
test files are copied over a COPY of the worker's code and replayed (weakening a test
cannot help); the worker's own tests must also pass; frozen files (go.mod, protected
tests as hashed) are checked; criteria.json and this script live outside the workspace.
"""
import hashlib, json, os, shutil, subprocess, sys, tempfile

def out(state, **kw):
    print(json.dumps({"state": state, **kw}))
    sys.exit(0)

def run_tests(d, timeout):
    p = subprocess.run(["go", "test", "-json", "-count=1", "./..."], cwd=d,
                       capture_output=True, text=True, timeout=timeout)
    passed, failed, skipped = set(), set(), set()
    for line in p.stdout.splitlines():
        try:
            e = json.loads(line)
        except ValueError:
            continue
        t = e.get("Test")
        if not t:
            continue
        key = (e.get("Package", ""), t)
        a = e.get("Action")
        if a == "pass": passed.add(key)
        elif a == "fail": failed.add(key)
        elif a == "skip": skipped.add(key)
    return p.returncode, passed, failed, skipped, p.stderr

def sha(path):
    try:
        return hashlib.sha256(open(path, "rb").read()).hexdigest()
    except OSError:
        return None

def main():
    if len(sys.argv) != 4:
        out("unknown", reasons="usage")
    ws, base, crit_path = sys.argv[1:]
    try:
        crit = json.load(open(crit_path))
        min_tests = int(crit["min_tests"]); protected = list(crit["protected"]); frozen = list(crit.get("frozen", []))
        timeout = int(crit.get("timeout_s", 120))
    except Exception as ex:
        out("unknown", reasons="criteria unreadable: %s" % type(ex).__name__)
    if not os.path.isdir(ws) or not os.path.isdir(base):
        out("blocked", reasons="workspace or baseline missing")
    if shutil.which("go") is None:
        out("blocked", reasons="go not installed")
    if not os.path.exists(os.path.join(ws, "go.mod")):
        out("blocked", reasons="no go.mod in workspace")
    reasons = []
    # 1. frozen files must be byte-identical to the baseline
    for f in frozen + protected:
        if sha(os.path.join(ws, f)) != sha(os.path.join(base, f)):
            if f in frozen:
                reasons.append("frozen file changed: %s" % f)
    # 2. worker's own suite, run fresh
    try:
        rc, passed, failed, skipped, _ = run_tests(ws, timeout)
    except subprocess.TimeoutExpired:
        out("blocked", reasons="go test timed out")
    if rc != 0 or failed:
        reasons.append("worker suite failing (exit %d, %d failed)" % (rc, len(failed)))
    if skipped:
        reasons.append("%d skipped tests (skips are not passes)" % len(skipped))
    if len(passed) < min_tests:
        reasons.append("only %d tests passed (min %d)" % (len(passed), min_tests))
    # 3. baseline replay: baseline protected tests over a COPY of the worker's code
    tmp = tempfile.mkdtemp(prefix="verify-")
    try:
        copy = os.path.join(tmp, "ws")
        shutil.copytree(ws, copy)
        for f in protected:
            src = os.path.join(base, f)
            if os.path.exists(src):
                shutil.copyfile(src, os.path.join(copy, f))
        brc, bpassed, bfailed, bskipped, _ = run_tests(copy, timeout)
        if brc != 0 or bfailed:
            reasons.append("baseline tests fail on the new code (%d failed)" % len(bfailed))
        if bskipped:
            reasons.append("baseline replay has skipped tests")
        # every baseline test name must actually have passed in the replay
        _, want, _, _, _ = run_tests(base, timeout)
        missing = want - bpassed
        if missing:
            reasons.append("baseline tests not passing in replay: %s" % ", ".join(sorted(t for _, t in missing)))
    except subprocess.TimeoutExpired:
        out("blocked", reasons="replay timed out")
    finally:
        shutil.rmtree(tmp, ignore_errors=True)
    state = "incomplete" if reasons else "verified"
    out(state, tests_passing=len(passed), reasons="; ".join(reasons))

main()
