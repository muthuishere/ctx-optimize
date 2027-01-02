#!/usr/bin/env bash
# Plant each bug, expect its check to fail with its own message, take it out again.
# usage: spikes/go-models/mutants/run.sh [name...]
set -u
cd "$(dirname "$0")/../../.." || exit 1
dir=spikes/go-models/mutants
if [ -n "$(git status --porcelain -- cmd internal ':(exclude,glob)**/*_test.go' | grep -v '^??')" ]; then echo "product code has local changes: refusing"; exit 1; fi
current=
restore() { [ -n "$current" ] && git apply -R "$current" && current=; }
trap restore EXIT
trap 'exit 1' INT TERM
out=$(mktemp)
total=0 caught=0 passed=
while IFS='|' read -r name pkg run expect not_on; do
	case "$name" in ''|\#*) continue ;; esac
	if [ $# -gt 0 ] && ! printf '%s\n' "$@" | grep -qx "$name"; then continue; fi
	if [ "$not_on" = windows ] && [ "$(go env GOOS)" = windows ]; then echo "no effect here  $name"; continue; fi
	total=$((total + 1))
	# the unchanged code must pass, or "caught" means nothing
	case "$passed" in
	*" $pkg:$run "*) ;;
	*)
		if ! go test "$pkg" -run "$run" -count=1 -timeout 30m </dev/null >"$out" 2>&1; then echo "BASELINE FAILS  $name"; tail -30 "$out"; continue; fi
		passed="$passed $pkg:$run "
		;;
	esac
	git apply "$dir/$name.patch" || { echo "NOT APPLIED     $name"; continue; }
	current="$dir/$name.patch"
	if go test "$pkg" -run "$run" -count=1 -timeout 30m </dev/null >"$out" 2>&1; then
		echo "NOT CAUGHT      $name"
	elif grep -qF "$expect" "$out"; then
		echo "caught          $name"
		caught=$((caught + 1))
	else
		echo "FAILED OTHERWISE $name"; tail -30 "$out"
	fi
	restore
done <"$dir/list.txt"
rm -f "$out"
echo "$caught of $total planted bugs caught"
[ "$caught" = "$total" ]
