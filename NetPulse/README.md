# NetPulse — Friendly Network Speed, Bandwidth & Bufferbloat Tester

**NetPulse** is a single-binary, zero-dependency network speed and bandwidth testing tool (written in pure Go) built to run natively on **Ubuntu Linux CLI** and **Windows PowerShell**.

Think of it as **`iperf3` redesigned for humans**:
- **Single port (`5209` TCP + UDP)** — no ephemeral port ranges to fight with firewalls.
- **Interactive Guided Wizard (`netpulse wizard`)** — walks you step-by-step and prints the exact equivalent CLI command so you learn as you go.
- **Built-in Encyclopedia (`netpulse explain`) & Cookbook (`netpulse examples`)** — plain-English explanations of every flag, metric, and networking concept right in your terminal.
- **Smart One-Word Presets** — `quick`, `thorough`, `10g`, `voip`, `video`, `bufferbloat`.
- **Automatic Idle vs. Loaded Latency (Bufferbloat Grading `A+`–`F`)** — finds why video calls freeze during uploads.
- **Standalone Internet Speed Test (`netpulse internet`)** — test ISP download, upload, latency, and bufferbloat with **no remote server needed**.
- **Live Terminal Bars, Sparkline Graphs & Plain-English Verdicts** — automatically enables ANSI colors on Windows PowerShell & Ubuntu Linux.
- **Export Anywhere** — save structured `--json`, Excel-ready `--csv`, and ticket/wiki-ready `--md` reports.

---

## Quick Start

### 1. Build (or copy the pre-built binary)

**Ubuntu Linux:**
```bash
cd Scripts/NetPulse
chmod +x build.sh
./build.sh
# Outputs:
#   bin/netpulse      (Ubuntu / Linux amd64)
#   bin/netpulse.exe  (Windows PowerShell amd64)
```

**Windows PowerShell:**
```powershell
cd Scripts\NetPulse
.\build.ps1
```

> Copy `bin/netpulse` to any Linux host or `bin/netpulse.exe` to any Windows machine — **no Go, Python, or DLL runtime is needed on target machines!**

---

### 2. Run Your First Test (Client & Server)

**Step 1 — Start the Server on Machine A:**

- **Ubuntu Linux:**
  ```bash
  ./bin/netpulse server
  ```
- **Windows PowerShell:**
  ```powershell
  .\bin\netpulse.exe server
  ```

The server automatically prints its local IP address(es) and the exact copy-paste client command to run on Machine B.

**Step 2 — Run a Test from Machine B:**

- **Ubuntu Linux:**
  ```bash
  ./bin/netpulse test <server-ip>                  # Upload (4 TCP streams + bufferbloat)
  ./bin/netpulse test <server-ip> -R               # Download (Reverse mode)
  ./bin/netpulse test <server-ip> --bidir          # Simultaneous Upload + Download
  ./bin/netpulse test <server-ip> --preset 10g     # 10GbE high-throughput tuning
  ./bin/netpulse test <server-ip> --preset voip    # VoIP / Teams UDP jitter & loss check
  ```
- **Windows PowerShell:**
  ```powershell
  .\bin\netpulse.exe test <server-ip>
  .\bin\netpulse.exe test <server-ip> -R
  .\bin\netpulse.exe test <server-ip> --bidir
  .\bin\netpulse.exe test <server-ip> --preset thorough --md report.md
  ```

---

### 3. Standalone Internet Speed Test (No Server Required)

- **Ubuntu Linux:**
  ```bash
  ./bin/netpulse internet
  ./bin/netpulse internet -t 10 --md isp-report.md
  ```
- **Windows PowerShell:**
  ```powershell
  .\bin\netpulse.exe internet
  .\bin\netpulse.exe internet --download-only
  ```

---

### 4. Interactive Wizard, Explanations & Examples

Never remember flags again — NetPulse teaches you directly in the terminal:

```bash
./bin/netpulse wizard                # Guided Q&A wizard (prints equivalent CLI command)
./bin/netpulse explain               # List all built-in networking & option topics
./bin/netpulse explain bufferbloat   # Deep dive on bufferbloat & grades (A+ to F)
./bin/netpulse explain streams       # Why -P parallel streams matter (BDP explained)
./bin/netpulse explain all           # Print the entire built-in manual
./bin/netpulse examples              # Copy-paste Ubuntu & PowerShell cookbook
./bin/netpulse examples udp          # Filter cookbook by category
```

---

## Smart Presets (`--preset`)

| Preset | Protocol | Direction | Streams | Duration | What It Tests |
| :--- | :---: | :---: | :---: | :---: | :--- |
| `quick` | TCP | Upload | 4 | 5s | Fast sanity check + bufferbloat |
| `thorough` | TCP | Bidirectional | 4 | 15s | Full-duplex upload + download + bufferbloat |
| `10g` | TCP | Upload | 8 | 10s | 10GbE tuning (`-l 256K -w 4M`) |
| `voip` | UDP | Bidirectional | 1 | 10s | 1 Mbps, 160-byte packets — Teams/Zoom/SIP jitter & loss |
| `video` | UDP | Download | 1 | 10s | 25 Mbps, 1200-byte packets — 4K video / conferencing |
| `bufferbloat` | TCP | Download | 4 | 10s | Latency inflation under full download load |

> Any flag you pass explicitly overrides the preset (for example: `--preset 10g -R -t 30`).

---

## All CLI Options (`netpulse test`)

Flags can be placed **before or after** `<host>`.

| Flag | Default | Plain-English Meaning |
| :--- | :--- | :--- |
| `--preset <name>` | *(none)* | Apply a built-in profile (`quick`, `thorough`, `10g`, `voip`, `video`, `bufferbloat`) |
| `-p, --port <num>` | `5209` | Single TCP + UDP port shared by control, data, and latency probes |
| `-t, --time <sec>` | `10` | Active measurement duration in seconds |
| `-O, --omit <sec>` | `1` (TCP) | Warmup seconds excluded from the final average (avoids TCP slow-start skew) |
| `-P, --streams <n>` | `4` (TCP) | Parallel streams (`1` = single app, `4` = general, `8+` = 10GbE / high-RTT WAN) |
| `-R, --reverse` | `false` | Server sends data to client (measures **download** instead of upload) |
| `--bidir` | `false` | Simultaneous **upload + download** full-duplex test |
| `-u, --udp` | `false` | UDP mode: measures exact packet loss %, out-of-order count, and RFC 3550 jitter |
| `-b, --bitrate <rate>` | `0` / `10M` | Target or limit rate (`500K`, `50M`, `1.5G`). Unlimited for TCP, `10M` safe default for UDP |
| `-l, --length <size>` | `128K` / `1200` | TCP read/write buffer size (`256K`) or UDP packet payload bytes (`160`, `1200`) |
| `-w, --window <size>` | OS auto | Socket send/receive buffer hint (e.g. `4M`) for high-BDP WAN / 10GbE links |
| `-i, --interval <sec>` | `1.0` | Live reporting interval in seconds (e.g. `0.5`, `1`, `2`) |
| `--no-latency` | `false` | Skip idle & loaded RTT (bufferbloat) measurements |
| `--unit <unit>` | `auto` | Output speed unit: `auto`, `Mbps`, `Gbps`, `Kbps`, `MB/s` |
| `--json <file>` | *(none)* | Export full structured results to JSON |
| `--csv <file>` | *(none)* | Export per-interval timeline to CSV (Excel-ready) |
| `--md <file>` | *(none)* | Export ticket/wiki-ready Markdown report |
| `--no-color` | `false` | Disable ANSI colors (also respects `NO_COLOR` env var) |
| `--plain` | `false` | Plain ASCII mode (no Unicode box/bar characters) |

---

## Firewall Setup (Server Machine Only)

NetPulse needs **only port `5209`** open inbound on the server machine:

- **Ubuntu (`ufw`):**
  ```bash
  sudo ufw allow 5209/tcp
  sudo ufw allow 5209/udp
  ```
- **Windows PowerShell (Run as Administrator):**
  ```powershell
  New-NetFirewallRule -DisplayName "NetPulse TCP" -Direction Inbound -Protocol TCP -LocalPort 5209 -Action Allow
  New-NetFirewallRule -DisplayName "NetPulse UDP" -Direction Inbound -Protocol UDP -LocalPort 5209 -Action Allow
  ```
