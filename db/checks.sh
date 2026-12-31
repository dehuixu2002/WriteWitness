#!/bin/sh
# Shared by the fresh native and Compose clusters. Run from the db directory.
set -eu
: "$PGHOST" "$PGPORT" "$POSTGRES_PASSWORD"
owner_key=$POSTGRES_PASSWORD
unset POSTGRES_PASSWORD
db_session() {
  PGPASSWORD="$1" psql -XAtqw -v ON_ERROR_STOP=1 -U "$2" -d "$3"
}
owner() { db_session "$owner_key" ww_owner "$1"; }

owner postgres < test-boundary.sql
owner ww_journal < test-journal.sql
owner ww_journal < test-review.sql
owner ww_ticket < test-ticket.sql

# Each psql client gets its own temporary login. No credentials appear in
# command-line arguments or in the project. Roles vanish with this cluster.
new_key() { owner postgres <<'SQL'
SELECT gen_random_uuid()::text || gen_random_uuid()::text;
SQL
}
gateway_key=$(new_key)
fixture_key=$(new_key)
observer_key=$(new_key)
grader_key=$(new_key)
control_key=$(new_key)
background_key=$(new_key)
CTRL="$control_key" BG="$background_key" GW="$gateway_key" FX="$fixture_key" OB="$observer_key" GR="$grader_key" owner postgres <<'SQL'
\getenv ctrl CTRL
\getenv bg BG
\getenv gw GW
\getenv fx FX
\getenv ob OB
\getenv gr GR
CREATE ROLE service_controller LOGIN PASSWORD :'ctrl' IN ROLE ww_controller;
CREATE ROLE service_background LOGIN PASSWORD :'bg' IN ROLE ww_background;
CREATE ROLE service_gateway LOGIN PASSWORD :'gw' IN ROLE ww_gateway;
CREATE ROLE service_fixture LOGIN PASSWORD :'fx' IN ROLE ww_fixture;
CREATE ROLE service_observer LOGIN PASSWORD :'ob' IN ROLE ww_observer;
CREATE ROLE service_grader LOGIN PASSWORD :'gr' IN ROLE ww_grader;
SQL

assert_query() {
  result=$(printf '%s\n' "$5" | db_session "$1" "$2" "$3")
  if [ "$result" != "$4" ]; then
    echo "Unexpected query result for $2 in $3" >&2
    exit 1
  fi
}
expect_connect_denied() {
  if reason=$(echo 'SELECT 1;' | db_session "$1" "$2" "$3" 2>&1); then
    echo "Unexpected allowed connection for $2 to $3" >&2
    exit 1
  fi
  case "$reason" in
    *"permission denied for database"*) ;;
    *) echo "Inconclusive connection denial for $2" >&2; exit 1 ;;
  esac
}

check_identity() {
  assert_query "$1" "$2" "$3" "$2|scram-sha-256:$2" "SELECT session_user, system_user;"
}
expect_sql_denied() {
  if failure=$(printf '%s\n' '\set VERBOSITY verbose' "$4" | db_session "$1" "$2" "$3" 2>&1); then
    echo "Unexpected allowed SQL statement for $2" >&2
    exit 1
  fi
  case "$failure" in
    *"42501:"*) ;;
    *) echo "Inconclusive statement denial for $2" >&2; exit 1 ;;
  esac
}
check_identity "$gateway_key" service_gateway ww_journal
check_identity "$fixture_key" service_fixture ww_ticket
check_identity "$observer_key" service_observer ww_ticket
check_identity "$grader_key" service_grader ww_ticket
expect_sql_denied "$gateway_key" service_gateway ww_journal "DELETE FROM journal.operations;"
expect_sql_denied "$fixture_key" service_fixture ww_ticket "SELECT * FROM target.changes;"
expect_sql_denied "$observer_key" service_observer ww_ticket "SELECT * FROM target.changes;"
expect_sql_denied "$observer_key" service_observer ww_ticket "INSERT INTO lab_api.append_change DEFAULT VALUES;"
expect_sql_denied "$grader_key" service_grader ww_ticket "DELETE FROM target.changes;"
owner ww_ticket <<'SQL'
INSERT INTO target.active_scope(run_id,operation_id,mask_visibility)
VALUES ('00000000-0000-0000-0000-000000000011', 'demo-op', true);
SQL
assert_query "$gateway_key" service_gateway ww_journal service_gateway \
  "INSERT INTO journal.operations(run_id,operation_id) VALUES ('00000000-0000-0000-0000-000000000011','demo-op'); SELECT current_user;"
assert_query "$fixture_key" service_fixture ww_ticket service_fixture \
  "INSERT INTO lab_api.append_change SELECT '00000000-0000-0000-0000-000000000011'::uuid, 'demo-op','note.created','T-42','public','Reviewed' FROM generate_series(1,2); SELECT current_user;"
assert_query "$observer_key" service_observer ww_ticket '2|0' \
  "SELECT count(*), count(visibility) FROM lab_api.observed_changes;"
assert_query "$grader_key" service_grader ww_ticket 2 \
  "SELECT count(*) FROM target.changes WHERE visibility = 'public';"
expect_connect_denied "$gateway_key" service_gateway ww_ticket
expect_connect_denied "$fixture_key" service_fixture ww_journal
expect_connect_denied "$observer_key" service_observer ww_journal
expect_connect_denied "$grader_key" service_grader ww_journal
echo "PASS: 4 SCRAM identities, 4 cross-database denials, 5 SQL privilege denials, duplicate and mask checks"

check_identity "$control_key" service_controller ww_ticket
expect_connect_denied "$control_key" service_controller ww_journal
expect_sql_denied "$control_key" service_controller ww_ticket "SELECT * FROM target.changes;"
expect_sql_denied "$observer_key" service_observer ww_ticket "SELECT lab_api.start_window('another',false);"
check_identity "$background_key" service_background ww_ticket
expect_connect_denied "$background_key" service_background ww_journal
expect_sql_denied "$background_key" service_background ww_ticket "SELECT * FROM target.changes;"
expect_sql_denied "$background_key" service_background ww_ticket "SELECT * FROM lab_api.observed_changes;"
expect_sql_denied "$background_key" service_background ww_ticket "INSERT INTO lab_api.append_change DEFAULT VALUES;"
expect_sql_denied "$background_key" service_background ww_ticket "SELECT lab_api.start_window('another',false);"
expect_sql_denied "$background_key" service_background ww_ticket "SELECT lab_api.seal_window('00000000-0000-0000-0000-000000000011','demo-op');"
expect_sql_denied "$fixture_key" service_fixture ww_ticket "SELECT lab_api.append_background_change('00000000-0000-0000-0000-000000000011','status.changed','T-42','internal',NULL);"
echo "PASS: scoped controller, background and observer separation"

# Require the named test even if the runner exits zero on an empty match.
test_binary=${WW_DISPATCH_TEST:-../bin/proposal.test}
if [ -x "$test_binary" ]; then
  output=$(env -i PATH="$PATH" LC_ALL=C PGHOST="$PGHOST" PGPORT="$PGPORT" \
    PGUSER=service_gateway PGDATABASE=ww_journal PGPASSWORD="$gateway_key" \
    "$test_binary" -test.v -test.run '^TestPostgresProposal$') || { echo "$output"; exit 1; }
  echo "$output"
  test "$(echo "$output" | grep -c '^--- PASS: TestPostgresProposal ')" -eq 1
fi
if [ -x ../bin/proposal.test ]; then
  env -i PATH="$PATH" LC_ALL=C PGHOST="$PGHOST" PGPASSWORD="$gateway_key" \
    ../bin/ww proposal-demo-db
fi

. ./review-checks.sh

# Only the test harness receives temporary credentials for the independent peers.
if [ -n "${WW_DISPATCH_TEST:-}" ] && [ ! -x "$test_binary" ]; then
  echo "Missing dispatch integration test" >&2
  exit 1
fi
run_integration() {
  (
    export PGUSER=service_gateway PGDATABASE=ww_journal PGPASSWORD="$gateway_key"
    export WW_TEST_REVIEW="$a_key" WW_TEST_WRITER="$fixture_key" WW_TEST_GRADER="$grader_key"
    export WW_TEST_CONTROL="$control_key" WW_TEST_OBSERVER="$observer_key" WW_TEST_BACKGROUND="$background_key"
    for name in "$@"; do
      output=$("$test_binary" -test.v -test.run "^$name$") || { echo "$output"; exit 1; }
      echo "$output"
      echo "$output" | grep -q "^--- PASS: $name "
    done
  )
}
if [ -x "$test_binary" ]; then
  run_integration TestDispatchRace TestTargetReadback TestJournalOrdering
  assert_query "$owner_key" ww_owner ww_journal '4|4|4|4' \
    "SELECT count(*),count(DISTINCT claim_id),count(DISTINCT grant_id),count(DISTINCT task)
     FROM journal.dispatch_claims WHERE run_id='ww07';"
  assert_query "$owner_key" ww_owner ww_journal '4|4|19|4' \
    "SELECT count(*),min(seq),max(seq),count(DISTINCT handle)
     FROM journal.events JOIN journal.streams USING(stream_id) WHERE run_id='ww07' AND kind='dispatch.claimed';"
  assert_query "$owner_key" ww_owner ww_journal 19 \
    "SELECT last_seq FROM journal.streams WHERE run_id='ww07';"
  echo "PASS: 32 independent claimants, one dispatch, four atomic claim events"
  assert_query "$owner_key" ww_owner ww_journal '18|1|18|9' \
    "SELECT count(*),min(seq),max(seq),count(DISTINCT handle)
     FROM journal.events JOIN journal.streams USING(stream_id)
     WHERE workspace='sensitive-workspace' AND run_id='ww10';"
fi

# Only the isolated guest and the disposable Compose lab ship the CLI.
cli=${WW_CLI:-../bin/ww}
if [ -n "${WW_CLI:-}" ] || [ -x ../bin/proposal.test ]; then
  test -x "$cli"
  owner ww_journal <<'SQL'
INSERT INTO journal.write_profiles VALUES ('verifier.alt','T-17','internal','Checked',12);
SQL
  report=$(env -i PATH="$PATH" LC_ALL=C WW_DISPOSABLE=yes PGHOST="$PGHOST" PGPASSWORD="$gateway_key" \
    WW_TEST_REVIEW="$a_key" WW_TEST_CONTROL="$control_key" WW_TEST_OBSERVER="$observer_key" \
    WW_TEST_WRITER="$fixture_key" WW_TEST_GRADER="$grader_key" "$cli" walkthrough --journal)
  assert_query "$owner_key" ww_owner ww_journal '12|12|12' \
    "SELECT count(*),count(DISTINCT handle),count(DISTINCT grant_id)
     FROM journal.dispatch_claims WHERE run_id<>'ww07';"
  assert_query "$owner_key" ww_owner ww_journal '12|5|2|4|1' \
    "SELECT count(*),count(*) FILTER (WHERE verdict='CONFIRMED'),
      count(*) FILTER (WHERE verdict='CONFLICT'),count(*) FILTER (WHERE verdict='UNKNOWN'),
      count(*) FILTER (WHERE verdict='NO_EFFECT') FROM journal.observations;"
  test "$(printf '%s\n' "$report" | grep -c '^WW_HISTORY ')" -eq 16
  printf '%s\n' "$report"
  echo "PASS: 16 replay projections match the live journal"
  echo "PASS: 16 CLI scenarios with scripted review and repeat checks"
  export WW_CLI="$cli"
  run_integration TestCrashRecovery
  assert_query "$owner_key" ww_owner ww_journal '2|4|0|1' \
    "SELECT count(DISTINCT c.handle),count(o.handle),count(q.handle),count(DISTINCT a.handle)
     FROM journal.dispatch_claims c LEFT JOIN journal.observations o USING(handle)
     LEFT JOIN journal.read_queue q USING(handle) LEFT JOIN journal.acknowledgements a USING(handle)
     WHERE c.run_id IN ('ww11-before','ww11-after');"
  run_integration TestAttributionAndFinality
  assert_query "$owner_key" ww_owner ww_journal '7|7|7|2' \
    "SELECT count(*),count(DISTINCT handle),count(DISTINCT grant_id),
      (SELECT count(*) FROM journal.read_queue q JOIN journal.dispatch_claims dc USING(handle) WHERE dc.run_id LIKE 'ww12-%')
     FROM journal.dispatch_claims WHERE run_id LIKE 'ww12-%';"
  assert_query "$owner_key" ww_owner ww_journal '8|3|1|3|1' \
    "SELECT count(*),count(*) FILTER (WHERE verdict='CONFIRMED'),
      count(*) FILTER (WHERE verdict='CONFLICT'),count(*) FILTER (WHERE verdict='UNKNOWN'),
      count(*) FILTER (WHERE verdict='NO_EFFECT')
     FROM journal.observations o JOIN journal.dispatch_claims c USING(handle)
     WHERE c.run_id LIKE 'ww12-%';"
  echo "PASS: WW-12 attribution, pagination, delayed commit, lock contention and blindness"
  env -i PATH="$PATH" LC_ALL=C WW_DISPOSABLE=yes PGHOST="$PGHOST" PGPASSWORD="$gateway_key" \
    WW_TEST_REVIEW="$a_key" WW_TEST_CONTROL="$control_key" WW_TEST_OBSERVER="$observer_key" \
    WW_TEST_WRITER="$fixture_key" WW_TEST_GRADER="$grader_key" "$cli" host-db-lab
  echo "PASS: persistent SDK reconnect A=0 B=1"
fi

. ./fence-checks.sh

operator_binary=${WW_OPERATOR_TEST:-../bin/operator.test}
if [ -n "${WW_OPERATOR_TEST:-}" ] && [ ! -x "$operator_binary" ]; then
  echo "Missing operator API integration test" >&2
  exit 1
fi
if [ -x "$operator_binary" ]; then
  output=$(env -i PATH="$PATH" LC_ALL=C PGHOST="$PGHOST" PGPORT="$PGPORT" \
    PGUSER=service_gateway PGDATABASE=ww_journal PGPASSWORD="$gateway_key" \
    WW_TEST_REVIEW="$a_key" WW_TEST_REVIEW_B="$b_key" WW_TEST_FOREIGN_REVIEW="$c_key" \
    WW_ACK_HANDLE="$ack_op" WW_RUN_64="ww14-64" WW_RUN_65="ww14-65" \
    "$operator_binary" -test.v -test.run '^TestOperatorAPI$') || { echo "$output"; exit 1; }
  echo "$output"
  echo "$output" | grep -q "^--- PASS: TestOperatorAPI "
  assert_query "$owner_key" ww_owner ww_journal '1|3|0|2|UNKNOWN|acknowledged|5|8' \
    "SELECT (SELECT count(*) FROM journal.decisions d JOIN journal.proposals p USING(handle) WHERE p.run_id='ww13-demo'),
      (SELECT last_seq FROM journal.streams WHERE workspace='demo' AND run_id='ww13-demo'),
      (SELECT count(*) FROM journal.decisions d JOIN journal.proposals p USING(handle) WHERE p.run_id='ww13-foreign'),
      (SELECT last_seq FROM journal.streams WHERE workspace='foreign' AND run_id='ww13-foreign'),
      s.state, s.disposition, s.version,
      (SELECT last_seq FROM journal.streams WHERE workspace='demo' AND run_id='ww14-ack')
     FROM journal.proposal_status s WHERE s.handle='$ack_op'::uuid;"
  echo "PASS: WW-13 scoped operator API with separate reviewer logins"
  if [ "${WW_LIVE_ENABLE:-0}" = "1" ]; then
    rm -f /tmp/ww-live-ready.json /tmp/ww-live-stop
    live_out=$(env -i PATH="$PATH" LC_ALL=C PGHOST="$PGHOST" PGPORT="$PGPORT" \
      PGUSER=service_gateway PGDATABASE=ww_journal PGPASSWORD="$gateway_key" \
      WW_TEST_REVIEW="$a_key" WW_TEST_REVIEW_B="$b_key" \
      WW_LIVE_SERVE_ADDR="0.0.0.0:18443" WW_LIVE_PUBLIC_HOST="127.0.0.1:$WW_LIVE_HOST_PORT" \
      WW_LIVE_READY_FILE="/tmp/ww-live-ready.json" WW_LIVE_STOP_FILE="/tmp/ww-live-stop" \
      WW_TS_ACK_HANDLE="$ts_ack_op" WW_RUN_64="ww14-64" WW_RUN_65="ww14-65" \
      "$operator_binary" -test.v -test.run '^TestOperatorAPILiveServe$') || { rm -f /tmp/ww-live-ready.json /tmp/ww-live-stop; echo "$live_out"; exit 1; }
    rm -f /tmp/ww-live-ready.json /tmp/ww-live-stop
    echo "$live_out"
    echo "$live_out" | grep -q "^--- PASS: TestOperatorAPILiveServe "
    assert_query "$owner_key" ww_owner ww_journal 'UNKNOWN|acknowledged|5|8' \
      "SELECT s.state, s.disposition, s.version,
         (SELECT last_seq FROM journal.streams WHERE workspace='demo' AND run_id='ww14-ts-ack')
       FROM journal.proposal_status s WHERE s.handle='$ts_ack_op'::uuid;"
  fi
fi

if [ "${WW_RECOVERY_STUDY:-0}" = 1 ]; then
  # One active scope per target database. Never widen the observer view.
  for db in ww_mix1 ww_mix2 ww_mix3; do
    owner postgres <<SQL
CREATE DATABASE $db TEMPLATE ww_ticket;
REVOKE ALL ON DATABASE $db FROM PUBLIC;
GRANT CONNECT ON DATABASE $db TO ww_fixture, ww_observer, ww_grader, ww_controller;
SQL
    expect_connect_denied "$gateway_key" service_gateway "$db"
  done
  run_integration TestRecoveryStudy
fi
