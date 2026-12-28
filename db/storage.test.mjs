import assert from "node:assert/strict"
import { execFileSync } from "node:child_process"
import { readFile } from "node:fs/promises"
import { test } from "node:test"
import { fileURLToPath } from "node:url"
import { PGlite } from "@electric-sql/pglite"

const sql = name => readFile(new URL(name + ".sql", import.meta.url), "utf8")
const binary = fileURLToPath(new URL("../bin/ww", import.meta.url))
const runID = "00000000-0000-0000-0000-000000000009"

async function withFreshDatabase(body) {
  const db = new PGlite()
  try {
    await db.exec(await sql("sql/roles"))
    await body(db)
  } finally {
    await db.close()
  }
}

test("the database catalog denies cross-database access", async () => {
  await withFreshDatabase(async db => {
    // Each CREATE DATABASE must run outside a transaction.
    for (const line of (await sql("sql/databases")).trim().split("\n")) {
      assert.match(line, /^[^;]+;$/)
      await db.exec(line)
    }
    await db.exec(await sql("test-boundary"))
  })
})

for (const name of ["journal", "ticket"]) {
  test(name + " permissions and isolation", async () => {
    await withFreshDatabase(async db => {
      await db.exec(await sql("sql/" + name))
      if (name === "journal") {
        await db.exec(await sql("sql/review"))
        await db.exec(await sql("sql/events"))
        await db.exec(await sql("sql/dispatch"))
      }
      await db.exec(await sql("test-" + name))
    })
  })
}

// One statement keeps the restricted header and effects on the same snapshot.
// The two synthetic worlds must remain byte-identical when visibility is hidden.
async function observe(db) {
  const rows = await db.transaction(async tx => {
    await tx.exec("SET LOCAL ROLE ww_observer")
    return (await tx.query(`SELECT w.baseline_version, w.sealed, w.record_count, w.operation_id,
        c.change_id, c.ticket, c.kind, c.visibility, c.body FROM lab_api.observed_window w
        LEFT JOIN lab_api.observed_changes c USING (run_id, operation_id)
        WHERE w.run_id=$1 AND w.operation_id='demo-op' ORDER BY c.change_id`, [runID])).rows
  })
  const header = rows[0]
  assert.ok(header, "missing window must never be classified as empty")
  const changes = rows.filter(row => row.change_id != null).map(row => ({
    changeId: "c" + row.change_id, operation: row.operation_id, kind: row.kind,
    ticket: row.ticket, noteId: "n" + row.change_id,
    visibility: row.visibility ?? undefined, body: row.body ?? undefined,
  }))
  const envelope = {
    schema: "ww.verifier-input.v1",
    authorization: { operation: "demo-op", ticket: "T-42", visibility: "internal",
      body: "Reviewed", count: 1, forbidOtherChanges: true },
    baseline: { version: header.baseline_version },
    observation: {
      source: "target.restricted_view", scope: ["notes", "ticket.status"],
      targetEnforcedClose: header.sealed, completeChangeSet: Number(header.record_count) === changes.length,
      attribution: "target_stamped_operation", recordCount: Number(header.record_count),
      missingFields: changes.some(r => r.visibility == null) ? ["visibility"] : [],
      changes,
    },
  }
  const input = JSON.stringify(envelope)
  const result = JSON.parse(execFileSync(binary, ["check"], {
    input, encoding: "utf8", timeout: 5000, maxBuffer: 65536, env: {},
  }))
  return { input, result }
}

async function seal(db) {
  await db.transaction(async tx => {
    await tx.exec("SET LOCAL ROLE ww_fixture")
    const { rows } = await tx.query("SELECT lab_api.seal_window($1,'demo-op') AS sealed", [runID])
    assert.equal(rows[0].sealed, true)
  })
}

async function append(db, visibility) {
  await db.transaction(async tx => {
    await tx.exec("SET LOCAL ROLE ww_fixture")
    await tx.query(
      "INSERT INTO lab_api.append_change VALUES ($1, 'demo-op', 'note.created', 'T-42', $2, 'Reviewed')",
      [runID, visibility],
    )
  })
}

test("two fresh ticket stores produce the same masked input for the Go verifier", async () => {
  const masked = []
  for (const visibility of ["internal", "public"]) {
    await withFreshDatabase(async db => {
      await db.exec(await sql("sql/ticket"))
      await db.query("INSERT INTO target.active_scope (run_id, operation_id, mask_visibility) VALUES ($1, 'demo-op', true)", [runID])
      assert.equal((await observe(db)).result.verdict, "UNKNOWN")
      await append(db, visibility)
      const open = await observe(db)
      assert.equal(open.result.verdict, "UNKNOWN")
      await seal(db)
      const hidden = await observe(db)
      assert.deepEqual(hidden.result, { verdict: "UNKNOWN", reason: "missing_visibility" })
      masked.push(hidden.input)

      await db.exec("UPDATE target.active_scope SET mask_visibility = false")
      const visible = await observe(db)
      if (visibility === "public") {
        assert.deepEqual(visible.result, { verdict: "CONFLICT", reason: "wrong_visibility" })
      } else {
        assert.deepEqual(visible.result, { verdict: "CONFIRMED", reason: "exact_change" })
      }
    })
  }
  assert.equal(masked[0], masked[1])
})

test("a seal distinguishes final absence from a late duplicate", async () => {
  for (const duplicate of [false, true]) {
    await withFreshDatabase(async db => {
      await db.exec(await sql("sql/ticket"))
      await db.query("INSERT INTO target.active_scope (run_id, operation_id, mask_visibility) VALUES ($1, 'demo-op', false)", [runID])
      assert.deepEqual((await observe(db)).result, { verdict: "UNKNOWN", reason: "open_window" })
      if (duplicate) {
        await append(db, "internal")
        assert.deepEqual((await observe(db)).result, { verdict: "UNKNOWN", reason: "open_window" })
        await append(db, "internal")
      }
      await seal(db)
      const expected = duplicate ? { verdict: "CONFLICT", reason: "duplicate_creation" }
        : { verdict: "NO_EFFECT", reason: "final_empty" }
      assert.deepEqual((await observe(db)).result, expected)
      await assert.rejects(append(db, "internal"), { code: "44000" })
      assert.deepEqual((await observe(db)).result, expected)
    })
  }
})

test("operator review enforces versions, expiry, exact intent, grant count and active policy", async () => {
  await withFreshDatabase(async db => {
    await db.exec(await sql("sql/journal"))
    await db.exec(await sql("sql/review"))
    await db.exec(await sql("sql/events"))
    await db.exec(await sql("sql/dispatch"))
    await db.exec(await sql("test-review"))
  })
})

test("a redacted PostgreSQL snapshot replays offline and rejects edits", async () => {
  await withFreshDatabase(async db => {
    for (const file of ["journal", "review", "events", "dispatch"]) await db.exec(await sql("sql/" + file))
    await db.exec("SET ROLE ww_gateway")
    await db.query(`INSERT INTO journal.proposals(workspace,run_id,task,slot,binding,payload,expires_at)
      VALUES('private-workspace','private-run','private-task','only',
        'private-identity'::bytea,'private-body'::bytea,clock_timestamp()+interval '10 minutes')`)
    const { rows } = await db.query(`SELECT * FROM journal.event_page('private-workspace','private-run',0,32) ORDER BY seq`)
    assert.equal(rows.length, 2)
    const [head] = rows
    const h = {
      schema: "ww.journal.v1", stream: head.stream_id, head: Number(head.last_seq),
      asOfUs: Number(head.as_of_us), checksum: head.checksum,
      events: rows.map(e => ({
        seq: Number(e.seq), operation: e.handle, stage: e.stage, kind: e.kind, occurredUs: Number(e.occurred_us),
        deadlineUs: Number(e.deadline_us), window: e.window_state, changes: e.changes, reason: e.reason,
      })),
    }
    const replay = history => execFileSync(binary, ["replay"], {
      input: JSON.stringify(history), encoding: "utf8", stdio: "pipe", env: {},
    })
    const output = replay(h)
    assert.doesNotMatch(output, /private-/)
    assert.deepEqual(JSON.parse(output).operations, [{
      operation: head.handle, version: 1, state: "PENDING", claimed: false, window: "", changes: -1, reason: "",
    }])
    assert.equal(replay(h), output)
    for (const edited of [
      { ...h, asOfUs: h.asOfUs + 1 },
      { ...h, events: h.events.slice(1) },
      { ...h, events: [...h.events].reverse() },
      { ...h, events: [h.events[0], h.events[0]] },
      { ...h, secret: "private-sentinel" },
    ]) {
      assert.throws(() => replay(edited), err =>
        err.status === 2 && !err.stdout && !err.stderr.includes("private-"))
    }
  })
})

test("background provenance stays distinct from operation rows and hides when masked", async () => {
  await withFreshDatabase(async db => {
    await db.exec(await sql("sql/ticket"))
    await db.transaction(async tx => {
      await tx.exec("SET LOCAL ROLE ww_controller")
      const { rows: [w] } = await tx.query("SELECT lab_api.start_attributed_window('demo-op', false, false) AS run_id")
      await tx.exec("SET LOCAL ROLE ww_background")
      await tx.query("SELECT lab_api.append_background_change($1,'status.changed','T-42','internal',NULL)", [w.run_id])
      await tx.exec("SET LOCAL ROLE ww_fixture")
      await tx.query("INSERT INTO lab_api.append_change VALUES ($1,'demo-op','note.created','T-42','internal','Reviewed')", [w.run_id])
      await tx.exec("SET LOCAL ROLE ww_observer")
      const { rows } = await tx.query("SELECT change_id, source, operation_id, kind FROM lab_api.observed_changes ORDER BY change_id")
      assert.deepEqual(rows.map(r => [Number(r.change_id), r.source, r.operation_id, r.kind]), [
        [1, "background", null, "status.changed"],
        [2, "operation", "demo-op", "note.created"],
      ])
      await tx.exec("SET LOCAL ROLE ww_controller")
      const { rows: [masked] } = await tx.query("SELECT lab_api.start_attributed_window('demo-op', true, true) AS run_id")
      await tx.exec("SET LOCAL ROLE ww_background")
      await tx.query("SELECT lab_api.append_background_change($1,'status.changed','T-42','public',NULL)", [masked.run_id])
      await tx.exec("SET LOCAL ROLE ww_fixture")
      await tx.query("INSERT INTO lab_api.append_change VALUES ($1,'demo-op','note.created','T-42','public','Reviewed')", [masked.run_id])
      await tx.exec("SET LOCAL ROLE ww_observer")
      const { rows: hidden } = await tx.query("SELECT source, operation_id, visibility FROM lab_api.observed_changes ORDER BY change_id")
      assert.deepEqual(hidden, [
        { source: null, operation_id: null, visibility: null },
        { source: null, operation_id: null, visibility: null },
      ])
    })
  })
})

test("review_snapshot reports total_count across 0, 64 and 65 proposals without hiding truncation", async () => {
  await withFreshDatabase(async db => {
    for (const file of ["journal", "review", "events", "dispatch"]) await db.exec(await sql("sql/" + file))
    await db.query(`INSERT INTO journal.reviewers(login,workspace,expires_at)
      VALUES (session_user,'demo',clock_timestamp()+interval '10 minutes')`)
    await db.exec("SET ROLE ww_reviewer")
    assert.equal((await db.query(`SELECT * FROM journal.review_snapshot('demo','empty',64)`)).rows.length, 0)
    await db.exec("RESET ROLE")
    await db.query(`INSERT INTO journal.proposals(workspace,run_id,task,slot,binding,payload,expires_at)
      SELECT 'demo','r64','t','s-'||i,'{}'::bytea,'{}'::bytea,clock_timestamp()+make_interval(secs=>60+i)
      FROM generate_series(1,64) i`)
    await db.query(`INSERT INTO journal.proposals(workspace,run_id,task,slot,binding,payload,expires_at)
      SELECT 'demo','r65','t','s-'||i,'{}'::bytea,'{}'::bytea,clock_timestamp()+make_interval(secs=>60+i)
      FROM generate_series(1,65) i`)
    await db.exec("SET ROLE ww_reviewer")
    const r64 = (await db.query(`SELECT * FROM journal.review_snapshot('demo','r64',64)`)).rows
    assert.equal(r64.length, 64)
    assert.equal(Number(r64[0].watermark), 128)
    assert.equal(Number(r64[0].total_count), 64)
    const r65 = (await db.query(`SELECT * FROM journal.review_snapshot('demo','r65',64)`)).rows
    assert.equal(r65.length, 64)
    assert.equal(Number(r65[0].watermark), 130)
    assert.equal(Number(r65[0].total_count), 65)
    assert.equal((await db.query(`SELECT * FROM journal.review_snapshot('foreign','r65',64)`)).rows.length, 0)
    assert.equal((await db.query(`SELECT * FROM journal.review_snapshot('demo','r65',65)`)).rows.length, 0)
  })
})
