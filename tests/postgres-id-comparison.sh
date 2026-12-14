#!/usr/bin/env bash
set -euo pipefail
umask 077

out=out/postgres-id-comparison
fixture=examples/commerce
config="$fixture/order-postgres-comparison.json"

run_case() {
    local scenario="$1" wrong_reference="$2" expected="$3"
    local directory="$out/$scenario" status=0
    mkdir -p "$directory"
    {
        cat "$fixture/seed.sql" "$fixture/order-links.sql"
        printf '\nCREATE TRIGGER remember_order_link AFTER INSERT ON public.orders\n'
        printf "FOR EACH ROW EXECUTE FUNCTION public.remember_order_link('%s');\n" "$wrong_reference"
    } >"$directory/seed.sql"

    bin/stateproof snapshot --seed "$directory/seed.sql" --out "$directory/commerce.dump"
    bin/stateproof record --config "$config" --script "$fixture/order-workflow.json" \
        --snapshot "$directory/commerce.dump" --out "$directory/recording.json"
    bin/stateproof verify --config "$config" --workflow "$directory/recording.json" \
        --snapshot "$directory/commerce.dump" --out "$directory/report.json" || status=$?
    if [[ "$status" != "$expected" ]]; then
        printf 'Expected exit %s for %s, got %s\n' "$expected" "$scenario" "$status" >&2
        return 1
    fi
}

run_case equivalent false 0
run_case wrong-reference true 1

python3 -I - "$out" <<'PY'
import json
import re
import sys
from pathlib import Path

directory = Path(sys.argv[1])
ids = {"baseline": "baseline-order-1", "candidate": "candidate-order-1"}
digests = set()

for scenario, outcome in (("equivalent", "equivalent"), ("wrong-reference", "regression")):
    report = json.loads((directory / scenario / "report.json").read_text())
    assert report["outcome"] == outcome, report
    assert report["equivalentInitialState"] and report["comparedSteps"] == 2, report
    assert report["httpDifferences"] == [], report
    summary = report["comparison"]
    assert re.fullmatch(r"[0-9a-f]{64}", summary["sha256"]), summary
    digests.add(summary["sha256"])
    matches = summary["generatedIDMatches"]
    assert len(matches) == 2 and {match["stepId"] for match in matches} == {"create-order", "find-order"}, matches
    for match in matches:
        assert match["pointer"] == "/id" and match["output"] == "orderId", match
        assert all(match[lane] == order_id for lane, order_id in ids.items()), match

    if outcome == "equivalent":
        assert report["databaseDifferences"] == [], report
        continue

    change, = report["databaseDifferences"]
    assert change["table"] == "public.order_links", change
    assert change["keyColumns"] == ["link_key"] and change["key"] == ["latest-order"], change
    assert change["before"] is None, change
    assert change["baselineOperation"] == change["candidateOperation"] == "insert", change
    wrong_reference = {"link_key": "latest-order", "order_id": ids["baseline"]}
    assert change["baseline"] == change["candidate"] == wrong_reference, change
    assert change["idCorrespondenceColumns"] == ["order_id"], change

assert len(digests) == 1, digests
print("Verified PostgreSQL ID equivalence and detected a wrong reference with identical raw rows.")
PY
