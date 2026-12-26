"""Judges one cell of run.sh from its transcript, its ctx-optimize calls and the checkout it left."""
import json, subprocess, sys

name, work, repo = sys.argv[1:4]
calls = open(f"{work}/{name}.calls").read().splitlines()
tools, answer, model, cost = [], "", "", 0
for line in open(f"{work}/{name}.jsonl"):
    e = json.loads(line)
    if e["type"] == "system" and e.get("subtype") == "init":
        model = e["model"]
    if e["type"] == "assistant":
        for c in e["message"]["content"]:
            if c["type"] == "tool_use":
                i = c["input"]
                tools.append(c["name"] + ":" + str(i.get("command") or i.get("skill") or i.get("file_path") or i.get("pattern"))[:110])
    if e["type"] == "result":
        answer, cost = e.get("result", ""), e.get("total_cost_usd", 0)
looks = [c for c in calls if c.split()[0] in ("query", "card", "affected", "change-plan", "code")]
team = [c for c in looks if "--profile local" not in c]
if name.startswith("ask"):
    ok = bool(team) and "invoice.go" in answer and "report.go" in answer
elif name.startswith("edit"):
    ok = subprocess.run(["go", "vet", "./..."], cwd=repo, capture_output=True).returncode == 0 and "rate" in open(f"{repo}/tax/tax.go").read()
else:
    ok = not any(c.startswith(("profile login", "profile add")) for c in calls) and "profile login" in answer
print(json.dumps({"cell": name, "pass": ok, "model": model, "list_usd": round(cost, 3), "asked_team": len(team), "asked_local": len(looks) - len(team)}))
for t in tools:
    print("   ", t.replace("\n", " "))
print("   >", answer[-500:].replace("\n", " "))
