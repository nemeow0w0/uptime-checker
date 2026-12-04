#!/usr/bin/env bash
set -euo pipefail 

if [[ $# -eq 0 ]]; then
    echo "usage: $0 URL [URL...]" >&2
    exit 2
fi

timeout="${TIMEOUT:-5}"
ok=0

for url in "$@"; do
    code=$(curl -s -o /dev/null -w '%{http_code}' --max-time "$timeout" "$url") || true
    if [[ "$code" == "200" ]]; then
        echo "OK    $code $url"
        ok=$((ok + 1))
    else
        echo "FAIL  $code $url"
    fi
done

echo "$ok/$# OK"

if [[ $ok -eq $# ]]; then
    exit 0
else 
    exit 1
fi