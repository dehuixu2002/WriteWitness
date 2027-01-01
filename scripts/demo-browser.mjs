// Listen only to the freshly launched child's stderr. Require a complete
// loopback endpoint line even when the browser splits it across chunks.
export function waitForWsUrl(proc, timeout = 45000) {
  return new Promise((resolve, reject) => {
    let buf = ""
    const timer = setTimeout(() => finish(), timeout)
    function finish(url) {
      clearTimeout(timer)
      proc.stderr.off("data", onData)
      proc.off("exit", stopped)
      proc.off("error", stopped)
      if (url) resolve(url)
      else reject(new Error("No local Chromium endpoint"))
    }
    const stopped = () => finish()
    function onData(chunk) {
      buf += chunk.toString()
      const match = buf.match(/DevTools listening on (ws:\/\/127\.0\.0\.1:\d+\/devtools\/browser\/[a-zA-Z0-9-]+)\r?\n/)
      if (match) finish(match[1])
      buf = buf.slice(-1024)
    }
    proc.stderr.on("data", onData)
    proc.once("exit", stopped)
    proc.once("error", stopped)
  })
}
