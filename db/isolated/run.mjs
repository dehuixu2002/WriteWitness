// Runs only the bundled disposable Linux image. No host mounts or network relay.
import { V86 } from "v86"
import { readFileSync } from "node:fs"
import { fileURLToPath } from "node:url"

const image = file => ({
  buffer: new Uint8Array(readFileSync(new URL("../../.local/ww-linux/" + file, import.meta.url))).buffer,
})
const guest = new V86({
  wasm_path: fileURLToPath(new URL("node_modules/v86/build/v86.wasm", import.meta.url)),
  bios: image("seabios.bin"),
  bzimage: image("vmlinuz-lts"),
  initrd: image("fixture.cpio"),
  cmdline: "console=ttyS0,115200n8 rdinit=/init random.trust_cpu=on tsc=reliable quiet",
  memory_size: 512 * 1024 * 1024,
  disable_speaker: true, disable_mouse: true, disable_keyboard: true, autostart: true,
})
let line = ""
let claims = 0
let readbacks = 0
let walkthroughs = 0
let histories = 0
let ordered = 0
let recovered = 0
let attributed = 0
let operators = 0
let fencing = 0
let passes = 0
let reviews = 0
let restarts = 0
guest.add_listener("serial0-output-byte", byte => {
  if (byte === 13) return
  if (byte !== 10) {
    line += String.fromCharCode(byte)
    return
  }
  console.log(line)
  if (line.startsWith("WW_HISTORY ") && JSON.parse(line.slice(11)).schema === "ww.journal.v1") histories++
  if (line.startsWith("--- PASS: TestCrashRecovery ")) recovered++
  if (line.startsWith("--- PASS: TestAttributionAndFinality ")) attributed++
  if (line.startsWith("--- PASS: TestOperatorAPI ")) operators++
  if (line.startsWith("PASS: WW-14 late-reader fencing")) fencing++
  if (line.startsWith("--- PASS: TestJournalOrdering ")) ordered++
  if (line.startsWith("WW_WALK ") && JSON.parse(line.slice(8)).length === 16) walkthroughs++
  if (line.startsWith("--- PASS: TestTargetReadback ")) readbacks++
  if (line.startsWith("PASS: 32 independent")) claims++
  if (line.startsWith("PASS: 4 SCRAM identities")) passes++
  if (line.startsWith("PASS: operator CLI, one winner")) reviews++
  if (line.trim() === '"restartChecked": true,') restarts++
  if (line === "WW_GUEST_FAIL") process.exit(1)
  if (line === "WW_GUEST_OK") process.exit(histories === 32 && recovered === 2 && attributed === 2 && operators === 2 && fencing === 2 && ordered === 2 && walkthroughs === 2 && readbacks === 2 && claims === 2 && passes === 2 && reviews === 2 && restarts === 2 ? 0 : 1)
  line = ""
})
setTimeout(() => {
  console.error("Isolated PostgreSQL test exceeded six minutes")
  process.exit(2)
}, 360_000)
