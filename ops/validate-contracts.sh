#!/usr/bin/env bash
# SAMADHAN — contract validation
# Run by CI and `make validate`. Catches:
#   1. Malformed JSON in Kafka schemas
#   2. Malformed OpenAPI YAML
#   3. Malformed Postgres DDL (applies to an ephemeral Postgres 16)
#   4. Enum drift between Kafka schemas, OpenAPI, and DDL
#
# Exits non-zero on any failure. Requires: python3, docker.

set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "${ROOT}"

ok()   { printf "  \033[32m✓\033[0m %s\n" "$1"; }
fail() { printf "  \033[31m✗\033[0m %s\n" "$1"; exit 1; }

echo "==> 1/4  Kafka JSON Schemas parse"
for f in contracts/kafka/*.json; do
    python3 -c "import json; json.load(open('${f}'))" 2>/dev/null \
        && ok "$(basename "${f}")" \
        || fail "$(basename "${f}") — invalid JSON"
done

echo
echo "==> 2/4  OpenAPI spec parses"
python3 -c "import yaml; yaml.safe_load(open('contracts/openapi/ai-service.v1.yaml'))" \
    && ok "ai-service.v1.yaml" \
    || fail "ai-service.v1.yaml — invalid YAML"

echo
echo "==> 3/4  Postgres DDL applies to ephemeral Postgres 16"
CID="samadhan-ddl-check-$$"
docker run --rm -d --name "${CID}" \
    -e POSTGRES_PASSWORD=check \
    -e POSTGRES_DB=check \
    postgres:16-alpine >/dev/null

trap 'docker stop "${CID}" >/dev/null 2>&1 || true' EXIT

# Wait until the target DB actually exists. pg_isready returns true while
# initdb is still running and POSTGRES_DB has not been created yet, so we
# probe with an actual `SELECT 1`.
ready=0
for _ in $(seq 1 40); do
    if docker exec "${CID}" psql -U postgres -d check -c "SELECT 1" >/dev/null 2>&1; then
        ready=1
        break
    fi
    sleep 0.5
done
if [[ "${ready}" -ne 1 ]]; then
    fail "ephemeral Postgres did not become ready within 20s"
fi

if docker exec -i "${CID}" psql -U postgres -d check -v ON_ERROR_STOP=1 -q \
        < contracts/schema.sql > /tmp/ddl-apply.out 2> /tmp/ddl-apply.err; then
    ok "schema.sql applies cleanly"
else
    echo "DDL failed. Errors:"
    cat /tmp/ddl-apply.err
    fail "schema.sql — invalid DDL"
fi

echo
echo "==> 4/4  Enum consistency across Kafka / OpenAPI / DDL"
python3 - <<'PY'
import json, re, sys, glob, yaml

def find_enum(o, target):
    if isinstance(o, dict):
        if o.get("properties", {}).get(target, {}).get("enum"):
            return sorted(o["properties"][target]["enum"])
        for v in o.values():
            r = find_enum(v, target)
            if r:
                return r
    elif isinstance(o, list):
        for x in o:
            r = find_enum(x, target)
            if r:
                return r
    return None

oa = yaml.safe_load(open("contracts/openapi/ai-service.v1.yaml"))
triaged = json.load(open("contracts/kafka/complaints.triaged.v1.schema.json"))
sql = open("contracts/schema.sql").read()

errors = []

# Channel enum: Kafka raw + OpenAPI + DDL CHECK
oa_channel = sorted(oa["components"]["schemas"]["Channel"]["enum"])
m = re.search(r"channel_touches\b.*?channel\s+VARCHAR\(\d+\)\s+NOT NULL\s+CHECK\s*\(channel\s+IN\s*\(([^)]+)\)\)", sql, re.S)
if not m:
    errors.append("channel CHECK constraint not found in schema.sql")
else:
    sql_channel = sorted(re.findall(r"'([^']+)'", m.group(1)))
    if sql_channel != oa_channel:
        errors.append(f"channel enum mismatch:\n  OpenAPI: {oa_channel}\n  SQL:     {sql_channel}")

# Category enum: Kafka triaged + OpenAPI
kafka_cat = find_enum(triaged, "category")
oa_cat = sorted(oa["components"]["schemas"]["TriageClassification"]["properties"]["category"]["enum"])
if kafka_cat != oa_cat:
    errors.append(f"category enum mismatch:\n  Kafka: {kafka_cat}\n  OpenAPI: {oa_cat}")

# Product enum
kafka_prod = find_enum(triaged, "product")
oa_prod = sorted(oa["components"]["schemas"]["TriageClassification"]["properties"]["product"]["enum"])
if kafka_prod != oa_prod:
    errors.append(f"product enum mismatch:\n  Kafka: {kafka_prod}\n  OpenAPI: {oa_prod}")

if errors:
    for e in errors:
        print(f"  \033[31m✗\033[0m {e}")
    sys.exit(1)
else:
    print("  \033[32m✓\033[0m channel · category · product enums aligned")
PY

echo
echo "All contracts valid."
