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
        await db.exec(await sql("sql/dispatch"))
      }
      await db.exec(await sql("test-" + name))
    })
  })
}

// Only lab_api.observed_changes contributes evidence. There is no closure
// barrier in this schema, so a matching or empty read cannot prove finality.
async function observe(db) {
  const rows = await db.transaction(async tx => {
    await tx.exec("SET LOCAL ROLE ww_observer")
    return (await tx.query("SELECT * FROM lab_api.observed_changes ORDER BY change_id")).rows
  })
  const changes = rows.map(row => ({
    changeId: "c" + row.change_id, operation: row.operation_id, kind: row.kind,
    ticket: row.ticket, noteId: "n" + row.change_id,
    visibility: row.visibility ?? undefined, body: row.body ?? undefined,
  }))
  const envelope = {
    schema: "ww.verifier-input.v1",
    authorization: { operation: "demo-op", ticket: "T-42", visibility: "internal",
      body: "Reviewed", count: 1, forbidOtherChanges: true },
    baseline: { version: 7 },
    observation: {
      source: "target.restricted_view", scope: ["notes", "ticket.status"],
      targetEnforcedClose: false, completeChangeSet: false,
      attribution: "target_stamped_operation", recordCount: rows.length,
      missingFields: rows.some(r => r.visibility == null) ? ["visibility"] : [],
      changes,
    },
  }
  const input = JSON.stringify(envelope)
  const result = JSON.parse(execFileSync(binary, ["check"], {
    input, encoding: "utf8", timeout: 5000, maxBuffer: 65536, env: {},
  }))
  return { input, result }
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
      const hidden = await observe(db)
      assert.deepEqual(hidden.result, { verdict: "UNKNOWN", reason: "missing_visibility" })
      masked.push(hidden.input)

      await db.exec("UPDATE target.active_scope SET mask_visibility = false")
      const visible = await observe(db)
      if (visibility === "public") {
        assert.deepEqual(visible.result, { verdict: "CONFLICT", reason: "wrong_visibility" })
      } else {
        assert.equal(visible.result.verdict, "UNKNOWN")
        await append(db, visibility)
        assert.deepEqual((await observe(db)).result, { verdict: "CONFLICT", reason: "duplicate_creation" })
      }
    })
  }
  assert.equal(masked[0], masked[1])
})

test("operator review enforces versions, expiry, exact intent, grant count and active policy", async () => {
  await withFreshDatabase(async db => {
    await db.exec(await sql("sql/journal"))
    await db.exec(await sql("sql/review"))
    await db.exec(await sql("sql/dispatch"))
    await db.exec(await sql("test-review"))
  })
})
