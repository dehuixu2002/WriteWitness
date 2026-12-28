# Sourced by checks.sh inside a disposable cluster only.
a_key=$(new_key)
b_key=$(new_key)
c_key=$(new_key)
A="$a_key" B="$b_key" C="$c_key" owner ww_journal <<'SQL'
\getenv a A
\getenv b B
\getenv c C
CREATE ROLE review_a LOGIN PASSWORD :'a' IN ROLE ww_reviewer;
CREATE ROLE review_b LOGIN PASSWORD :'b' IN ROLE ww_reviewer;
CREATE ROLE review_c LOGIN PASSWORD :'c' IN ROLE ww_reviewer;
INSERT INTO journal.reviewers(login,workspace,expires_at)
SELECT u,'demo',clock_timestamp()+interval '4 minutes' FROM unnest(ARRAY['review_a','review_b']) u;
INSERT INTO journal.reviewers(login,workspace,expires_at)
VALUES ('review_c','foreign',clock_timestamp()+interval '4 minutes');
SQL
check_identity "$a_key" review_a ww_journal
check_identity "$b_key" review_b ww_journal
check_identity "$c_key" review_c ww_journal
expect_connect_denied "$a_key" review_a ww_ticket
expect_connect_denied "$c_key" review_c ww_ticket
expect_sql_denied "$gateway_key" service_gateway ww_journal "SELECT journal.decide(gen_random_uuid(),1,'approve');"
expect_sql_denied "$gateway_key" service_gateway ww_journal "SELECT * FROM journal.decisions;"
expect_sql_denied "$gateway_key" service_gateway ww_journal "SELECT journal.active_reviewer('demo');"
expect_sql_denied "$gateway_key" service_gateway ww_journal "SELECT * FROM journal.review_snapshot('demo','run',8);"
expect_sql_denied "$gateway_key" service_gateway ww_journal "SELECT * FROM journal.review_stream_head('demo','run');"
expect_sql_denied "$gateway_key" service_gateway ww_journal "SELECT * FROM journal.review_events('demo','run',0,8);"
expect_sql_denied "$a_key" review_a ww_journal "UPDATE journal.proposals SET payload=payload;"
expect_sql_denied "$a_key" review_a ww_journal "SELECT * FROM journal.decisions;"
echo "PASS: separate reviewer logins and restricted gateway"
# The guest's proposal test creates the pending card used below.
if [ ! -x ../bin/proposal.test ] || [ ! -x ../bin/ww ]; then return 0; fi

op=$(echo "SELECT handle FROM journal.proposals WHERE workspace='demo';" | owner ww_journal)
review_cli() {
  login=$1
  password=$2
  shift 2
  env -i PATH="$PATH" LC_ALL=C PGHOST="$PGHOST" PGUSER="$login" PGPASSWORD="$password" ../bin/ww "$@"
}
card=$(review_cli review_a "$a_key" review "$op")
echo "$card" | grep -q '"version": 1'
echo "$card" | grep -q '"bodyBytes": 8'
echo "$card" | grep -q '"visibility": "internal"'
echo "$card" | grep -q '"activePolicy": 7'
assert_query "$a_key" review_a ww_journal 0 "SELECT count(*) FROM journal.review_cards WHERE handle<>'$op';"

# Both processes start from the same visible version.
tmp=$(mktemp -d)
review_cli review_a "$a_key" decide "$op" 1 approve >"$tmp/a" 2>&1 &
first=$!
review_cli review_b "$b_key" decide "$op" 1 reject >"$tmp/b" 2>&1 &
second=$!
wins=0
if wait "$first"; then wins=$((wins+1)); fi
if wait "$second"; then wins=$((wins+1)); fi
test "$wins" = 1
grep -q 'ww: STALE' "$tmp/a" "$tmp/b"
rm "$tmp/a" "$tmp/b"
rmdir "$tmp"
assert_query "$a_key" review_a ww_journal 2 "SELECT version FROM journal.review_cards WHERE handle='$op';"
assert_query "$gateway_key" service_gateway ww_journal 1 "SELECT count(*) FROM journal.proposal_status WHERE handle='$op' AND state IN ('APPROVED','DENIED');"
assert_query "$b_key" review_b ww_journal STALE "SELECT journal.decide('$op',1,'approve');"
echo "PASS: operator CLI, one winner, one stale decision, replay rejected"
