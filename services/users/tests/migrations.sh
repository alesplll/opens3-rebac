#!/usr/bin/env bash
# Verify both the first migration and a restart with the same PostgreSQL volume.
set -euo pipefail
cd "$(dirname "$0")/../../.."
for tool in docker jq grpcurl; do
    command -v "$tool" >/dev/null || { echo "Missing $tool" >&2; exit 1; }
done

project="users-migrations-$(date +%s)-$$"
compose=(docker compose -p "$project" --profile services)
cleanup() {
    if (( $? != 0 )); then
        "${compose[@]}" logs --tail=40 migrator-users users >&2 || true
    fi
    "${compose[@]}" down -v
}
trap cleanup EXIT

sql() {
    "${compose[@]}" exec -T postgres-users psql -XAt -v ON_ERROR_STOP=1 \
        -U "${USERS_DB_USER:-users_user}" -d "${USERS_DB_NAME:-users_db}" -c "$1"
}

start_users() {
    "${compose[@]}" up -d "$@" users
    local migrator
    migrator=$("${compose[@]}" ps -aq migrator-users)
    [[ $(docker inspect -f '{{.State.Status}}:{{.State.ExitCode}}' "$migrator") == exited:0 ]]
    for attempt in {1..30}; do
        if grpcurl -max-time 2 -plaintext localhost:50054 describe user_v1.UserV1 >/dev/null 2>&1; then
            return
        fi
        sleep 1
    done
    echo "Users gRPC did not start" >&2
    return 1
}

start_users --build
sql 'SELECT id, name, email, password, created_at, updated_at FROM users LIMIT 0'
sql 'SELECT id, user_id, changed_at, ip_address FROM password_change_logs LIMIT 0'
history='SELECT id, version_id, is_applied FROM goose_db_version ORDER BY id'
before=$(sql "$history")
[[ $(sql 'SELECT count(*) FROM goose_db_version WHERE version_id=20260309000000 AND is_applied') == 1 ]]

request='{"user_info":{"name":"Migration Test","email":"migration@example.com"},"password":"Test-pass-23!","password_confirm":"Test-pass-23!"}'
id=$(grpcurl -max-time 10 -plaintext -d "$request" localhost:50054 user_v1.UserV1/Create | jq -er '.id | select(length > 0)')
"${compose[@]}" down
start_users
[[ $(sql "$history") == "$before" ]]
grpcurl -max-time 10 -plaintext -d "{\"id\":\"$id\"}" localhost:50054 user_v1.UserV1/Get |
    jq -e --arg id "$id" '.user.id == $id and .user.userInfo.email == "migration@example.com"'
echo "PASS: users schema, migration history and user survived restart"
