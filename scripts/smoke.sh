#!/usr/bin/env bash
# End-to-end smoke test for the async judging pipeline.
#
# Prerequisites: deploy/docker-compose.dev.yml is up, migrations are applied,
# and cmd/api + cmd/worker are running from the repository root with the
# default config (TESTCASE_STORE=fs, root ./var/testcase-store).
#
# Seeds one user, contest and A+B problem (idempotent, fixed ids), then submits
# solutions across languages and asserts each verdict.
set -euo pipefail

API=${API:-http://localhost:8080}
STORE=${TESTCASE_FS_ROOT:-./var/testcase-store}
COMPOSE="docker compose -f deploy/docker-compose.dev.yml"
TIMEOUT=${SMOKE_TIMEOUT:-180}

USER_ID=00000000-0000-4000-8000-000000000001
CONTEST_ID=00000000-0000-4000-8000-000000000002
PROBLEM_ID=00000000-0000-4000-8000-000000000003

psql() { $COMPOSE exec -T postgres psql -U gojudge -d gojudge -v ON_ERROR_STOP=1 -qtA "$@"; }

seed() {
  psql <<SQL
INSERT INTO users (id, email, password_hash, display_name, role)
VALUES ('$USER_ID', 'smoke@example.test', 'x', 'smoke', 'participant') ON CONFLICT DO NOTHING;
INSERT INTO contests (id, organizer_id, title, starts_at, ends_at, status)
VALUES ('$CONTEST_ID', '$USER_ID', 'smoke', now() - interval '1 day', now() + interval '365 days', 'published')
ON CONFLICT DO NOTHING;
INSERT INTO problems (id, contest_id, slug, title, position, time_limit_ms, memory_limit_mb, output_limit_kb, checker_type)
VALUES ('$PROBLEM_ID', '$CONTEST_ID', 'a-plus-b', 'A + B', 1, 1000, 128, 64, 'token') ON CONFLICT DO NOTHING;
SQL

  local i=0
  while IFS='|' read -r input output; do
    i=$((i + 1))
    local tid key in_sum out_sum
    tid=$(printf '00000000-0000-4000-8001-%012d' "$i")
    key="tests/$PROBLEM_ID/$tid"
    mkdir -p "$STORE/tests/$PROBLEM_ID"
    printf '%s\n' "$input" > "$STORE/$key.in"
    printf '%s\n' "$output" > "$STORE/$key.out"
    in_sum=$(sha256sum "$STORE/$key.in" | cut -d' ' -f1)
    out_sum=$(sha256sum "$STORE/$key.out" | cut -d' ' -f1)
    psql <<SQL
INSERT INTO test_cases (id, problem_id, position, input_key, output_key, input_size, output_size, input_sha256, output_sha256)
VALUES ('$tid', '$PROBLEM_ID', $i, '$key.in', '$key.out',
        $(stat -c %s "$STORE/$key.in"), $(stat -c %s "$STORE/$key.out"), '$in_sum', '$out_sum')
ON CONFLICT DO NOTHING;
SQL
  done <<'TESTS'
1 2|3
100 200|300
-5 5|0
TESTS
}

submit() { # language source -> submission id
  local body
  body=$(jq -n --arg u "$USER_ID" --arg p "$PROBLEM_ID" --arg l "$1" --arg s "$(printf '%s' "$2" | base64 -w0)" \
    '{user_id:$u, problem_id:$p, language:$l, source_code:$s}')
  curl -sf -X POST "$API/submissions" -H 'Content-Type: application/json' -d "$body" | jq -r .id
}

declare -a NAMES IDS WANTS
add() { # name language expected-verdict source
  NAMES+=("$1"); WANTS+=("$3"); IDS+=("$(submit "$2" "$4")")
}

seed

add "cpp AC" cpp AC '#include <iostream>
int main(){long long a,b;std::cin>>a>>b;std::cout<<a+b<<"\n";}'
add "go AC" go AC 'package main
import "fmt"
func main(){var a,b int;fmt.Scan(&a,&b);fmt.Println(a+b)}'
add "python AC" python AC 'a,b=map(int,input().split());print(a+b)'
add "cpp WA" cpp WA '#include <iostream>
int main(){long long a,b;std::cin>>a>>b;std::cout<<a-b<<"\n";}'
add "cpp CE" cpp CE 'int main(){ return x; }'
add "python RE" python RE 'raise SystemExit(3)'
add "python TLE" python TLE 'while True: pass'
# Volatile page writes: an unused allocation may legally be optimised away.
add "cpp MLE" cpp MLE '#include <cstdlib>
int main(){size_t n=1ul<<30; volatile char* p=(volatile char*)std::malloc(n);
for(size_t i=0;i<n;i+=4096) p[i]=1; return p[4096]-1;}'
add "python OLE" python OLE 'while True: print("x"*1000)'

deadline=$((SECONDS + TIMEOUT))
fail=0
printf '%-12s %-6s %-6s %-9s %8s %10s  %s\n' CASE WANT GOT STATE TIME_MS MEM_KB ID
for i in "${!IDS[@]}"; do
  while :; do
    view=$(curl -sf "$API/submissions/${IDS[$i]}")
    state=$(jq -r .state <<<"$view")
    [[ $state == finished || $state == failed ]] && break
    if ((SECONDS > deadline)); then break; fi
    sleep 1
  done
  got=$(jq -r '.verdict // "-"' <<<"$view")
  mem=$(jq -r '.memory_used_kb // 0' <<<"$view")
  mark=ok
  [[ $got == "${WANTS[$i]}" ]] || { mark=FAIL; fail=1; }
  # Runs that ended on their own must report memory, however short they were.
  # TLE/OLE runs are killed before the supervisor can report; CE never runs.
  case $got in AC | WA | RE | MLE) ((mem > 0)) || { mark="FAIL(no memory)"; fail=1; } ;; esac
  printf '%-12s %-6s %-6s %-9s %8s %10s  %s %s\n' "${NAMES[$i]}" "${WANTS[$i]}" "$got" "$state" \
    "$(jq -r '.execution_time_ms // "-"' <<<"$view")" "$(jq -r '.memory_used_kb // "-"' <<<"$view")" "${IDS[$i]}" "$mark"
done
exit $fail
