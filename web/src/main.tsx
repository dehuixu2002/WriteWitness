import { useState } from "react"
import { createRoot } from "react-dom/client"
import report from "./report.json"
import "./style.css"

type Run = (typeof report.runs)[number]
const labels: Record<string, string> = {
  internal: "Internal note", public: "Public note",
  "masked-internal": "Hidden visibility · A", "masked-public": "Hidden visibility · B",
  "lost-reply": "Missing reply",
  "exit-before": "Interrupted write · A", "exit-after": "Interrupted write · B",
  refused: "Refused write", race: "Concurrent submissions",
}
const pairs: Record<string, string> = {
  internal: "public", public: "internal",
  "masked-internal": "masked-public", "masked-public": "masked-internal",
  "exit-before": "exit-after", "exit-after": "exit-before",
  "lost-reply": "exit-after", refused: "exit-before", race: "internal",
}
const reasons: Record<string, [string, string]> = {
  wrong_visibility: ["The note was public.", "The target accepted the request. Its record shows a public note, while the approval allowed only an internal note."],
  exact_change: ["One internal note was recorded.", "The final view contains exactly one matching note and no other changes attributed to this operation."],
  missing_visibility: ["Visibility is missing.", "The view shows a note on the right ticket. Both a public note and an internal note would look identical here."],
  observer_unavailable: ["The outcome is unresolved.", "The process exited without a reply or a readable target view. Retrying could create a duplicate."],
  final_empty: ["No change was recorded.", "The target closed the operation and returned a complete empty view. A tool error alone would leave the outcome open."],
}
const reply: Record<string, string> = {
  accepted: "Accepted", connection_lost: "Connection lost", tool_error: "Tool error", invalid_response: "Invalid response",
}

function Badge({ value }: { value: string }) {
  return <span className={"badge " + value}>{value.replaceAll("_", " ")}</span>
}

function Detail({ run, select }: { run: Run; select: (id: string) => void }) {
  const { decision: d, scenario } = run
  const { reason, verdict } = d.result
  const [title, explanation] = reasons[reason] ?? ["Review required.", "The verifier returned an unrecognized reason."]
  const pair = pairs[scenario]
  return <section className="detail panel" aria-labelledby="decision-title">
    <div aria-live="polite">
      <div className="eyebrow"><span>Verifier decision</span><Badge value={verdict}/></div>
      <h2 id="decision-title">{title}</h2>
      <p className="explain">{explanation}</p>
    </div>
    <dl className="evidence">
      <div><dt>Approved action</dt><dd>One internal note on <strong>T-42</strong></dd></div>
      <div><dt>Tool response</dt><dd>{reply[d.reply] ?? d.reply}</dd></div>
      <div><dt>Reason code</dt><dd><code>{reason}</code></dd></div>
      <div><dt>Valid submissions</dt><dd>{run.requests}</dd></div>
    </dl>
    <details className="truth">
      <summary>Reveal test-only evidence</summary>
      <p>The harness checks these facts after the verifier finishes.</p>
      <dl className="facts">
        <div><dt>Target calls</dt><dd>{run.targetCalls}</dd></div>
        <div><dt>Notes created</dt><dd>{run.targetRows}</dd></div>
        <div><dt>Visibility</dt><dd>{run.truthVisibility}</dd></div>
      </dl>
    </details>
    <details className="trace">
      <summary>Inspect MCP trace</summary>
      <dl className="evidence">
        <div><dt>Operation</dt><dd><code>{run.operation}</code></dd></div>
        <div><dt>Runner → gateway</dt><dd><code>{run.outerProtocol} · #{d.outerRPC}</code></dd></div>
        <div><dt>Gateway → target</dt><dd><code>{d.innerProtocol} · #{run.innerRPC}</code></dd></div>
      </dl>
      <p>Request IDs belong to separate sessions. The first ID identifies the winning request.</p>
    </details>
    <button className="compare" onClick={() => select(pair)}>Compare with {labels[pair]} <span aria-hidden="true">→</span></button>
  </section>
}

function App() {
  const [selected, select] = useState("public")
  const run = report.runs.find(r => r.scenario === selected)!
  return <>
    <header><div className="wrap top">
      <div className="brand"><svg width="32" height="32" viewBox="0 0 32 32" aria-hidden="true">
        <rect width="32" height="32" rx="8" fill="#006958"/>
        <path d="M6 10l5 13 5-10 5 10 5-13" stroke="white" strokeWidth="2.7" strokeLinecap="round" strokeLinejoin="round" fill="none"/>
      </svg>WriteWitness</div>
      <span className="meta">Local lab <b>·</b> Synthetic data</span>
    </div></header>
    <main className="wrap">
      <div className="intro">
        <div><h1>Write verification</h1><p>Compare the tool response with the effect recorded on ticket T-42.</p></div>
        <div className="profile">MCP stdio <span> / </span> Go SDK {report.sdk}</div>
      </div>
      <div className="grid">
        <nav className="panel cases" aria-label="Recorded scenarios">
          <div className="eyebrow">Scenarios <span className="count">{report.runs.length}</span></div>
          {report.runs.map((r,i) =>
            <button type="button" key={r.scenario} onClick={() => select(r.scenario)}
              aria-pressed={selected === r.scenario}>
              <span className="num">{String(i+1).padStart(2,"0")}</span>
              <span>{labels[r.scenario] ?? r.scenario}</span>
              <Badge value={r.decision.result.verdict}/>
            </button>)}
        </nav>
        <Detail key={selected} run={run} select={select}/>
      </div>
      <footer>Read-only snapshot. Each scenario starts fresh. Concurrent submissions share a single gateway process. Restart protection is pending.</footer>
    </main>
  </>
}

createRoot(document.getElementById("root")!).render(<App/>)
