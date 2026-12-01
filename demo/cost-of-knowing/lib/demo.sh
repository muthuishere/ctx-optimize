# Sourced by SPEAKER beats and rehearse.sh. Needs: C (corpus checkout), OUT (folder with baseline/), HERE (demo dir), env pinned to temp HOME/store.
G=gson/src/main/java/com/google/gson/Gson.java
d_sizes()   { (cd "$C" && for f in "$@"; do printf '%-28s %8s bytes %6s lines  ~%s tokens (bytes/4, estimate)\n' "$(basename $f)" "$(wc -c < $f | tr -d ' ')" "$(wc -l < $f | tr -d ' ')" "$(( $(wc -c < $f) / 4 ))"; done); }
d_read()    { (cd "$C" && cat -n "$G" | wc -c); }
d_grep()    { (cd "$C" && rg -n toJson --glob '*.java' . | wc -lc); }
d_hook()    { # d_hook <baseline-file> <Read|Grep|Bash>: run the real hook, print what stays in context (first 12 lines)
  python3 "$HERE/lib/measure.py" payload "$2" "$OUT/baseline/$1" "$C" | ctx-optimize hook post-tool | python3 "$HERE/lib/measure.py" shown "$2" | head -12; }
d_recover() { # d_recover <artifact> <line>: an exact original line, from the saved copy
  ctx-optimize read-lines "$1" --from "$2" --to "$2"; }
d_image()   { ( cd "$C"; f="$OUT/baseline/screenshot-1920x1080.png"; sips -g pixelWidth -g pixelHeight "$f" | tail -2; ls -l "$f" | awk '{print $5" bytes"}'
  p=$(printf '{"hook_event_name":"PreToolUse","tool_name":"Read","tool_input":{"file_path":"%s"},"session_id":"demo","cwd":"%s"}' "$f" "$C" | ctx-optimize hook pre-tool | python3 -c 'import sys,json;print(json.load(sys.stdin)["hookSpecificOutput"]["updatedInput"]["file_path"])')
  sips -g pixelWidth -g pixelHeight "$p" | tail -2; echo "est tokens = ceil(w/28)*ceil(h/28): 1920x1080 -> 2691, 1024x576 -> 777 (estimate)"; echo "copy: $p"; shasum -a 256 "$f" | cut -c1-16 ); }
d_graph()   { (cd "$C" && ctx-optimize change-plan TypeToken.getType | head -20; echo "--- vs the grep chain:"; rg -n '\bgetType\(' --glob '*.java' . | wc -lc); }
d_card()    { (cd "$C" && ctx-optimize card JsonArray.asList | head -14); }
d_miss()    { (cd "$C" && ctx-optimize affected TypeToken.isAssignableFrom | head -4; echo "--- text says:"; rg -l 'isAssignableFrom\(' --glob '*.java' . | wc -l); }
