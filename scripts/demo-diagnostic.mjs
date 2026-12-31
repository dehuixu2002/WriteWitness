// Public CI logs must never receive child arguments, response bodies or assertion values.
export function diagnostic(error) {
  const frame = String(error?.stack ?? "").split("\n")
    .find(line => /^\s+at /.test(line) && /demo-(lab-smoke|chromium-e2e)\.mjs:\d+:\d+/.test(line))
  const site = frame?.match(/demo-(lab-smoke|chromium-e2e)\.mjs:\d+:\d+/)?.[0]
  const kind = error?.code === "ERR_ASSERTION" ? "assertion" : "execution"
  return `Demo ${kind} failed at ${site ?? "unknown location"}`
}
