#!/usr/bin/env bash
set -euo pipefail
umask 077

tmp="$(mktemp -d)"
pid=''
cleanup() {
    if [[ -n "$pid" ]]; then
        kill -TERM "$pid" 2>/dev/null || true
        wait "$pid" 2>/dev/null || true
    fi
    rm -rf "$tmp"
}
trap cleanup EXIT

projects() {
    docker ps -a --format '{{.Label "com.docker.compose.project"}}' | awk '/^stateproof-/' | sort -u
}
networks() {
    docker network ls --format '{{.Name}}' | awk '/^stateproof-[0-9a-f]+_lane$/' | sort -u
}
before_projects="$(projects)"
before_networks="$(networks)"
fixture=examples/commerce
args=(--config "$fixture/config.json" --script "$fixture/refund-workflow.json")

expect_incomplete() {
    local status=0
    "$@" || status=$?
    if [[ "$status" != 2 ]]; then
        printf 'Expected exit 2, got %s\n' "$status" >&2
        return 1
    fi
}

printf '%s\n' 'CREATE TABL malformed;' > "$tmp/bad.sql"
expect_incomplete bin/stateproof snapshot --seed "$tmp/bad.sql" --out "$tmp/invalid.dump"
test ! -e "$tmp/invalid.dump"

printf '%s\n' 'invalid archive' > "$tmp/bad.dump"
expect_incomplete bin/stateproof record "${args[@]}" --snapshot "$tmp/bad.dump" --out "$tmp/no-recording.json"
test ! -e "$tmp/no-recording.json"

expect_incomplete bin/stateproof verify --config "$fixture/config.json" --snapshot "$tmp/bad.dump" \
    --workflow out/demo/recording.json --out "$tmp/checksum.json"
python3 -I - "$tmp/checksum.json" <<'PY'
import json
import sys
from pathlib import Path

report = json.loads(Path(sys.argv[1]).read_text())
assert report["outcome"] == "incomplete" and "checksum" in report["failure"], report
PY

python3 -I - "$fixture/config.json" "$tmp/never-ready.json" <<'PY'
import json
import sys
from pathlib import Path

config = json.loads(Path(sys.argv[1]).read_text())
config["readyPath"] = "/missing-readiness"
Path(sys.argv[2]).write_text(json.dumps(config))
PY
expect_incomplete bin/stateproof verify --config "$tmp/never-ready.json" --snapshot out/demo/commerce.dump \
    --workflow out/demo/recording.json --out "$tmp/readiness.json"
python3 -I - "$tmp/readiness.json" <<'PY'
import json
import sys
from pathlib import Path

report = json.loads(Path(sys.argv[1]).read_text())
assert report["outcome"] == "incomplete" and "readiness deadline" in report["failure"], report
PY

bin/stateproof record --config "$tmp/never-ready.json" --script "$fixture/refund-workflow.json" \
    --snapshot out/demo/commerce.dump --out "$tmp/interrupted.json" &
pid=$!
runner_is_up() {
    local services
    services="$(docker ps --filter 'label=com.docker.compose.service=runner' --format '{{.Label "com.docker.compose.project"}}')"
    [[ "$services" == *stateproof-* ]]
}
for ((attempt = 0; attempt < 120; attempt++)); do
    if runner_is_up; then
        break
    fi
    sleep 0.25
done
runner_is_up
kill -TERM "$pid"
expect_incomplete wait "$pid"
pid=''
test ! -e "$tmp/interrupted.json"
test "$(projects)" = "$before_projects"
test "$(networks)" = "$before_networks"
printf 'Verified incomplete reporting and cleanup after seed, restore, readiness, and interruption failures.\n'
