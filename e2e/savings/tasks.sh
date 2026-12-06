# Shared by run.sh (Claude Code) and run_opencode.sh (OpenCode): the five task prompts, fixture prep and the on-disk correctness check.
# Expects HERE (e2e/savings), REPO, WORK (with fx/app.log and fx/screen.png) and GIN to be set by the caller.
PROMPT_noisy="Run the Go test suite in this directory (go test ./...) and tell me which subtests fail and why. Write the failing subtest names, one per line (like TestSuite/caseNN), each followed by a dash and the reason, to answer.txt. Reply with only DONE."
PROMPT_nav="This directory is the gin web framework (Go). Find where the method handleHTTPRequest is defined and which functions call it. Write the file name of the definition on the first line and the names of the calling functions on the following lines (one per line) to answer.txt. Reply with only DONE."
PROMPT_log="app.log in this directory is a web server request log. Among the requests with status=500, which one had the highest latency_ms (not upstream_ms)? Write its request id and its path, separated by a space, to answer.txt. Reply with only DONE."
PROMPT_image="screen.png in this directory is a screenshot of a desktop. Look at it with your read tool, then write the exact error code and the region shown in the error dialog to answer.txt (code first, then region, separated by a space). Reply with only DONE."
PROMPT_edit="In this Go module, add a second parameter 'upper bool' to the function Normalize in util.go: when upper is true it returns the trimmed string upper-cased instead of lower-cased. Update every caller, including the tests, to pass false. Make sure go build ./... and go test ./... pass. Reply with only DONE."

prep_ws() { # task ws
  local task=$1 ws=$2
  case $task in
    noisy) cp "$REPO"/e2e/source/fixture/go.mod "$REPO"/e2e/source/fixture/noisy_test.go "$ws/";;
    nav)   (cd "$GIN" && tar -c --exclude=.git .) | tar -x -C "$ws";;
    log)   cp "$WORK/fx/app.log" "$ws/";;
    image) cp "$WORK/fx/screen.png" "$ws/";;
    edit)  cp "$HERE"/fixtures/edit/*.go "$HERE"/fixtures/edit/go.mod "$ws/";;
  esac
  (cd "$ws" && git init -q 2>/dev/null; git add -A >/dev/null 2>&1; git -c user.name=t -c user.email=t@t commit -qm base >/dev/null 2>&1; true)
}
check() { # task ws -> yes|no
  local task=$1 ws=$2 a="$2/answer.txt"
  case $task in
    noisy) local n extra; n=$(grep -oE 'case(07|21|33)' "$a" 2>/dev/null | sort -u | tr '\n' ','); extra=$(grep -oE 'case[0-9]{2}' "$a" 2>/dev/null | sort -u | wc -l | tr -d ' ')
           [ "$n" = "case07,case21,case33," ] && [ "$extra" = 3 ] && echo yes || echo no;;
    nav)   [ -f "$a" ] && head -1 "$a" | grep -q 'gin.go' && grep -q 'ServeHTTP' "$a" && grep -q 'HandleContext' "$a" && echo yes || echo no;;
    log)   [ -f "$a" ] && grep -q 'r-04417' "$a" && grep -q '/api/v2/invoices/export' "$a" && echo yes || echo no;;
    image) [ -f "$a" ] && grep -qi '4172' "$a" && grep -qi 'eu-west-3' "$a" && echo yes || echo no;;
    edit)  cp "$HERE/fixtures/edit_check/zz_check_test.go.txt" "$ws/zz_check_test.go"
           local left; left=$(grep -nE '(^|[^A-Za-z])Normalize\(' "$ws"/*.go | grep -v 'func Normalize' | grep -v zz_check | grep -vc ', false)')
           (cd "$ws" && go build ./... >/dev/null 2>&1 && go vet ./... >/dev/null 2>&1 && go test ./... >/dev/null 2>&1) && [ "$left" = 0 ] && echo yes || echo no;;
  esac
}

