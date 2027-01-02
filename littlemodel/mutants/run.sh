#!/usr/bin/env bash
# Plant each bug in a throwaway copy of the library and expect the named test to
# fail. usage: mutants/run.sh [name...]
set -u
cd "$(dirname "$0")/.." || exit 1
copy=$(mktemp -d) && out=$(mktemp) || exit 1
trap 'rm -rf "$copy" "$out" 2>/dev/null' EXIT
trap 'exit 1' INT TERM
export GOWORK=off GIT_CEILING_DIRECTORIES="$copy/.."
cp -R . "$copy/clean"
total=0 caught=0
# the unchanged copy must pass, or "caught" means nothing
if ! (cd "$copy/clean" && go test -count=1 -timeout 10m ./...) >"$out" 2>&1; then echo "BASELINE FAILS"; cat "$out"; exit 1; fi
while IFS='|' read -r name test; do
	case "$name" in '' | \#*) continue ;; esac
	if [ $# -gt 0 ] && ! printf '%s\n' "$@" | grep -qx "$name"; then continue; fi
	total=$((total + 1))
	# a new folder each time: on Windows a hung child of the last bug locks its own
	bug="$copy/bug$total" && cp -R "$copy/clean" "$bug"
	(cd "$bug" && git apply "mutants/$name.patch") || { echo "NOT APPLIED      $name"; continue; }
	if diff -r "$copy/clean" "$bug" >/dev/null; then echo "CHANGED NOTHING  $name"; continue; fi
	if (cd "$bug" && go test -count=1 -timeout 10m -run "^$test\$" .) </dev/null >"$out" 2>&1; then
		echo "NOT CAUGHT       $name"
	elif grep -qF -- "--- FAIL: $test" "$out"; then
		echo "caught           $name ($test)"
		caught=$((caught + 1))
	else
		echo "FAILED OTHERWISE $name"
		tail -30 "$out"
	fi
done <mutants/list.txt
echo "$caught of $total planted bugs caught"
[ "$total" -gt 0 ] && [ "$caught" = "$total" ]
