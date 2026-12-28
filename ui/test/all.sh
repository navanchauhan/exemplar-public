#!/bin/sh
# Runs the browser journeys side by side and shows what failed.
cd "$(dirname "$0")/../.." || exit 1
d=$(mktemp -d); bad=0
for t in ${*:-write review figure access feel}; do [ -f ui/test/$t.mjs ] && { (JSON_OUT=${OUT:-$d}/$t.json node ui/test/$t.mjs > "$d/$t.log" 2>&1; echo $? > "$d/$t.code") & }; done
wait
for f in "$d"/*.log; do n=$(basename "$f" .log); echo "== $n"; if [ -n "$V" ]; then cat "$f"; else grep -v '^PASS' "$f"; fi; [ "$(cat "$d/$n.code")" = 0 ] || bad=1; done
exit $bad
