# Sourced by checks.sh inside a disposable cluster only.
# 1. Two independent service_gateway connections exercise late-reader fencing.
# 2. Real expired leases prepare UNKNOWN + disposition='required' rows for WW-14 API tests.

make_claimed_op() {
  rid=$1
  trun=$2
  op=$(owner ww_journal <<'SQL'
SELECT gen_random_uuid()::text;
SQL
)
  OP="$op" RID="$rid" owner ww_journal <<'SQL' >/dev/null
\getenv op OP
\getenv rid RID
WITH exp AS (SELECT date_trunc('second',clock_timestamp())+interval '10 minutes' AS deadline)
INSERT INTO journal.proposals(workspace,run_id,task,slot,handle,binding,payload,expires_at)
SELECT 'demo',:'rid','task','only',:'op'::uuid,
  convert_to(jsonb_build_object(
    'workspace','demo','run',:'rid','task','task','slot','only',
    'role','assistant','subject','alice','route','ticket.add_note',
    'targetVersion',7,'toolRevision','note.v1','verifier','verifier.v1',
    'policyEpoch',7,'expiresAt',extract(epoch FROM exp.deadline)::bigint
  )::text,'UTF8'),
  convert_to('{"ticket":"T-42","visibility":"internal","body":"Reviewed"}','UTF8'),
  exp.deadline
FROM exp;
SQL
  assert_query "$a_key" review_a ww_journal APPROVED \
    "SELECT journal.decide('$op'::uuid,1,'approve');"
  assert_query "$gateway_key" service_gateway ww_journal 1 \
    "SELECT count(*) FROM journal.proposals WHERE handle='$op'::uuid
       AND journal.claim_dispatch(handle,binding,'$trun'::uuid) IS NOT NULL;"
  printf '%s\n' "$op"
}

fence_trun=$(printf '%s\n' "SELECT gen_random_uuid()::text;" | owner ww_journal)
fence_op=$(make_claimed_op ww14-fence "$fence_trun")

# Record generation 0 UNKNOWN / open_window.
assert_query "$gateway_key" service_gateway ww_journal t \
  "SELECT journal.record_observation(handle,binding,'UNKNOWN','open_window','open',0,'$fence_trun'::uuid,0)
   FROM journal.proposals WHERE handle='$fence_op'::uuid;"

# Lease generation 1 to session A, then expire it and lease generation 2 to session B.
printf '%s\n' "UPDATE journal.read_queue SET due_at='-infinity' WHERE handle='$fence_op'::uuid;" | owner ww_journal >/dev/null
assert_query "$gateway_key" service_gateway ww_journal 1 \
  "SELECT lease FROM journal.take_reads('demo','ww14-fence',1);"
printf '%s\n' "UPDATE journal.read_queue SET due_at='-infinity' WHERE handle='$fence_op'::uuid;" | owner ww_journal >/dev/null
assert_query "$gateway_key" service_gateway ww_journal 2 \
  "SELECT lease FROM journal.take_reads('demo','ww14-fence',1);"

# Session B opens a transaction holding the read_queue lock and records gen 2 CONFIRMED.
fence_dir=$(mktemp -d)
mkfifo "$fence_dir/in_b"
(
  PGPASSWORD="$gateway_key" psql -XAtqw -v ON_ERROR_STOP=1 -U service_gateway -d ww_journal < "$fence_dir/in_b" > "$fence_dir/out_b" 2>&1
) &
pid_b=$!
exec 3>"$fence_dir/in_b"
cat >&3 <<SQL
BEGIN;
SELECT journal.record_observation(handle,binding,'CONFIRMED','exact_change','closed',1,'$fence_trun'::uuid,2)
  FROM journal.proposals WHERE handle='$fence_op'::uuid;
\echo READY
SQL
# Wait until session B holds the lock and emitted READY.
tries=0
while ! grep -q '^READY$' "$fence_dir/out_b" 2>/dev/null; do
  tries=$((tries+1))
  if [ "$tries" -gt 100 ]; then
    echo "Session B did not reach lock barrier" >&2
    cat "$fence_dir/out_b" >&2
    exec 3>&-
    wait "$pid_b" || true
    rm -rf "$fence_dir"
    exit 1
  fi
  sleep 0.05
done

# Check stale gen 1 is rejected even while gen 2 is uncommitted.
assert_query "$gateway_key" service_gateway ww_journal f \
  "SELECT journal.record_observation(handle,binding,'NO_EFFECT','final_empty','closed',0,'$fence_trun'::uuid,1)
   FROM journal.proposals WHERE handle='$fence_op'::uuid;"

# A competing gen 2 writer on another connection blocks on session B's read_queue lock (55P03).
if b_lock=$(printf '%s\n' "\set VERBOSITY verbose" "SET lock_timeout='150ms';" \
  "SELECT journal.record_observation(handle,binding,'NO_EFFECT','final_empty','closed',0,'$fence_trun'::uuid,2) FROM journal.proposals WHERE handle='$fence_op'::uuid;" \
  | db_session "$gateway_key" service_gateway ww_journal 2>&1); then
  echo "Unexpectedly bypassed session B row lock" >&2
  exec 3>&-
  wait "$pid_b" || true
  rm -rf "$fence_dir"
  exit 1
fi
case "$b_lock" in
  *"55P03:"*) ;;
  *) echo "Expected 55P03 lock timeout for competing gen 2 writer, got: $b_lock" >&2; exec 3>&-; wait "$pid_b" || true; rm -rf "$fence_dir"; exit 1 ;;
esac

# Commit session B, then verify late session A is rejected and event/observation counts do not move.
printf 'COMMIT;\n\\q\n' >&3
exec 3>&-
wait "$pid_b"
grep -q '^t$' "$fence_dir/out_b"
rm -rf "$fence_dir"

assert_query "$gateway_key" service_gateway ww_journal f \
  "SELECT journal.record_observation(handle,binding,'NO_EFFECT','final_empty','closed',0,'$fence_trun'::uuid,1)
   FROM journal.proposals WHERE handle='$fence_op'::uuid;"
assert_query "$owner_key" ww_owner ww_journal '2|8|0|CONFIRMED|5' \
  "SELECT (SELECT count(*) FROM journal.observations WHERE handle='$fence_op'::uuid),
    (SELECT last_seq FROM journal.streams WHERE workspace='demo' AND run_id='ww14-fence'),
    (SELECT count(*) FROM journal.read_queue WHERE handle='$fence_op'::uuid),
    s.state, s.version
   FROM journal.proposal_status s WHERE s.handle='$fence_op'::uuid;"
echo "PASS: WW-14 late-reader fencing across two independent connections"

# Prepare real UNKNOWN + disposition='required' rows (3 expired leases -> auto-escalated on 4th scan).
make_required_op() {
  rid=$1
  trun=$(printf '%s\n' "SELECT gen_random_uuid()::text;" | owner ww_journal)
  op=$(make_claimed_op "$rid" "$trun")
  for g in 1 2 3; do
    printf '%s\n' "UPDATE journal.read_queue SET due_at='-infinity' WHERE handle='$op'::uuid;" | owner ww_journal >/dev/null
    assert_query "$gateway_key" service_gateway ww_journal "$g" \
      "SELECT lease FROM journal.take_reads('demo','$rid',1);"
  done
  printf '%s\n' "UPDATE journal.read_queue SET due_at='-infinity' WHERE handle='$op'::uuid;" | owner ww_journal >/dev/null
  assert_query "$gateway_key" service_gateway ww_journal 0 \
    "SELECT count(*) FROM journal.take_reads('demo','$rid',1);"
  assert_query "$owner_key" ww_owner ww_journal 'UNKNOWN|required|4|7' \
    "SELECT s.state, s.disposition, s.version,
       (SELECT last_seq FROM journal.streams WHERE workspace='demo' AND run_id='$rid')
     FROM journal.proposal_status s WHERE s.handle='$op'::uuid;"
  printf '%s\n' "$op"
}

ack_op=$(make_required_op ww14-ack)
ts_ack_op=$(make_required_op ww14-ts-ack)

# Prepare 64- and 65-proposal runs for live snapshot boundary checks.
owner ww_journal <<'SQL' >/dev/null
INSERT INTO journal.proposals(workspace,run_id,task,slot,binding,payload,expires_at)
SELECT 'demo','ww14-64','t','s-'||i,'{}'::bytea,'{}'::bytea,clock_timestamp()+make_interval(secs=>120+i)
FROM generate_series(1,64) i;
INSERT INTO journal.proposals(workspace,run_id,task,slot,binding,payload,expires_at)
SELECT 'demo','ww14-65','t','s-'||i,'{}'::bytea,'{}'::bytea,clock_timestamp()+make_interval(secs=>120+i)
FROM generate_series(1,65) i;
SQL
