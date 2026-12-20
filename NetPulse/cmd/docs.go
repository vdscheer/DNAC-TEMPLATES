package cmd

import (
	"fmt"
	"io"
	"strings"

	"netpulse/internal/protocol"
	"netpulse/internal/ui"
)

type explainTopic struct {
	Key        string
	Aliases    []string
	Category   string
	Title      string
	Short      string
	What       string
	Why        string
	WhenToTune string
	WatchOut   string
	LinuxEx    string
	PSEx       string
}

var explainTopics = []explainTopic{
	{
		Key:        "tcp",
		Aliases:    []string{"--tcp"},
		Category:   "Protocols",
		Title:      "TCP Mode (Default)",
		Short:      "Measures maximum reliable real-world throughput (like file copy, HTTP, SMB, backups).",
		What:       "TCP is the default test protocol. It uses reliable, ordered delivery with automatic congestion control and retransmissions — the same transport used by web browsing, SSH, SMB, SCP, and backups.",
		Why:        "It tells you the fastest realistic speed an application can achieve over your link without dropping data.",
		WhenToTune: "Default for almost every LAN, WAN, VPN, and Wi-Fi speed test. Pair with -P (parallel streams) on high-latency or 10GbE links.",
		WatchOut:   "A single TCP stream on a high-latency link (e.g., 50ms WAN) can look artificially slow because of TCP window/BDP limits — not because the pipe is small.",
		LinuxEx:    "./netpulse test 10.0.0.5 -t 10 -P 4",
		PSEx:       ".\\netpulse.exe test 10.0.0.5 -t 10 -P 4",
	},
	{
		Key:        "udp",
		Aliases:    []string{"-u", "--udp"},
		Category:   "Protocols",
		Title:      "UDP Mode (-u / --udp)",
		Short:      "Measures packet loss, out-of-order packets, and RFC 3550 jitter at a fixed target bitrate.",
		What:       "Unlike TCP, UDP sends datagrams at a steady pace you choose (-b) without slowing down for congestion or retransmitting dropped packets.",
		Why:        "Essential for testing real-time traffic (VoIP, Microsoft Teams, Zoom, video streaming, telemetry, gaming) where packet loss and jitter matter far more than raw bulk speed.",
		WhenToTune: "Use --preset voip or --preset video, or set -u -b <rate> to find the maximum loss-free speed of a link.",
		WatchOut:   "Always specify a sensible bitrate (-b). NetPulse defaults UDP to a safe 10M (10 Mbps) so you don't accidentally flood a shared link. If loss jumps suddenly, you've exceeded link or queue capacity.",
		LinuxEx:    "./netpulse test 10.0.0.5 -u -b 50M -t 10",
		PSEx:       ".\\netpulse.exe test 10.0.0.5 -u -b 50M -t 10",
	},
	{
		Key:        "streams",
		Aliases:    []string{"-P", "--streams", "parallel", "bdp"},
		Category:   "Tuning Options",
		Title:      "Parallel Streams (-P / --streams)",
		Short:      "Number of simultaneous connections used to saturate fast or high-latency links.",
		What:       "Opens N parallel TCP connections at the same time and sums their throughput. NetPulse defaults to 4 streams (iperf3 defaults to 1).",
		Why:        "On high-speed (1G/10G) or high-latency (WAN/VPN) links, one TCP stream can stall waiting for acknowledgments (the Bandwidth-Delay Product limit) or hit a single CPU core ceiling. Multiple streams fill the pipe evenly.",
		WhenToTune: "Use -P 1 to test single-app transfer speed (like one SCP/SMB copy). Use -P 4 (default) for general LAN/WAN. Use -P 8 to -P 16 for 10GbE+ links or high-RTT transoceanic WANs.",
		WatchOut:   "Too many streams (e.g., 64+) adds CPU and context-switch overhead without improving results on normal 1G links.",
		LinuxEx:    "./netpulse test 10.0.0.5 -P 8 -t 15",
		PSEx:       ".\\netpulse.exe test 10.0.0.5 -P 8 -t 15",
	},
	{
		Key:        "reverse",
		Aliases:    []string{"-R", "--reverse", "download"},
		Category:   "Direction",
		Title:      "Reverse / Download Mode (-R / --reverse)",
		Short:      "Server sends data to client (measures your download speed instead of upload).",
		What:       "By default (just like iperf3), the client sends data to the server (measuring client UPLOAD). Adding -R flips the direction so the server sends and the client receives (measuring client DOWNLOAD).",
		Why:        "Many networks — Wi-Fi, ISP circuits, firewalls, VPN concentrators, and asymmetric QoS links — have very different download vs upload speeds.",
		WhenToTune: "Always test both directions (or use --bidir) when troubleshooting slow user complaints.",
		WatchOut:   "With UDP reverse (-u -R), NetPulse automatically sends a small UDP punch-through packet from client to server so NAT/stateful firewalls allow return packets through.",
		LinuxEx:    "./netpulse test 10.0.0.5 -R",
		PSEx:       ".\\netpulse.exe test 10.0.0.5 -R",
	},
	{
		Key:        "bidir",
		Aliases:    []string{"--bidir", "bidirectional", "duplex"},
		Category:   "Direction",
		Title:      "Bidirectional Mode (--bidir)",
		Short:      "Tests upload and download at the exact same time (full-duplex stress test).",
		What:       "Sends traffic from client -> server AND server -> client simultaneously, reporting both speeds side-by-side every second.",
		Why:        "Exposes half-duplex cabling issues, shared Wi-Fi airtime contention, firewall throughput limits, and asymmetric WAN bottlenecks that one-way tests miss.",
		WhenToTune: "Use whenever validating a switch uplink, firewall throughput, VPN tunnel, or checking for duplex mismatches.",
		WatchOut:   "On half-duplex links or Wi-Fi, upload and download share the same medium so combined throughput stays roughly equal to one-way speed. On full-duplex wired Ethernet, BOTH directions should approach line rate simultaneously!",
		LinuxEx:    "./netpulse test 10.0.0.5 --bidir -P 4",
		PSEx:       ".\\netpulse.exe test 10.0.0.5 --bidir -P 4",
	},
	{
		Key:        "bitrate",
		Aliases:    []string{"-b", "--bitrate", "bandwidth", "rate"},
		Category:   "Tuning Options",
		Title:      "Target Bitrate / Rate Limit (-b / --bitrate)",
		Short:      "Caps transfer speed (e.g. 50M, 1G, 500K). Required for controlled UDP testing.",
		What:       "Limits how fast NetPulse sends data. Accepts K (Kbps), M (Mbps), G (Gbps) — e.g. -b 100M or -b 1.5G. Use 0 for unlimited (default on TCP).",
		Why:        "In UDP mode, -b controls the exact test rate so you can verify zero packet loss at a specific SLA (like a 100 Mbps MPLS circuit). In TCP mode, -b lets you test safely on production links without starving other users.",
		WhenToTune: "Set -b to 80–90% of your SLA rate to test safely on live production circuits, or step it upward in UDP mode until packet loss appears.",
		WatchOut:   "Values are in BITS per second (Mbps), not bytes (MB/s). 100 Mbps = 12.5 MB/s.",
		LinuxEx:    "./netpulse test 10.0.0.5 -u -b 100M",
		PSEx:       ".\\netpulse.exe test 10.0.0.5 -u -b 100M",
	},
	{
		Key:        "duration",
		Aliases:    []string{"-t", "--time", "time"},
		Category:   "Timing",
		Title:      "Test Duration (-t / --time)",
		Short:      "How many seconds to measure throughput (default: 10s).",
		What:       "Controls the active measurement duration in seconds (not counting any warmup seconds set by -O).",
		Why:        "Short tests (3–5s) are great for quick sanity checks. Longer tests (30–60s) expose thermal throttling, ISP burst buckets, firewall session policing, and intermittent drops.",
		WhenToTune: "Use -t 5 for quick checks, -t 10 (default) for standard runs, -t 30 to -t 60 to test sustained link capacity.",
		WatchOut:   "A 60-second test at 1 Gbps transfers ~7.5 GB of data — be mindful on metered cellular/satellite links!",
		LinuxEx:    "./netpulse test 10.0.0.5 -t 30",
		PSEx:       ".\\netpulse.exe test 10.0.0.5 -t 30",
	},
	{
		Key:        "omit",
		Aliases:    []string{"-O", "--omit", "warmup"},
		Category:   "Timing",
		Title:      "Omit Warmup Seconds (-O / --omit)",
		Short:      "Skips the first N seconds from the final average so TCP slow-start doesn't drag down your score.",
		What:       "TCP connections always start slowly and ramp up ('TCP slow-start'). NetPulse defaults to -O 1 (1 second warmup), tagging those rows [warmup] and excluding them from the average.",
		Why:        "Gives you an accurate steady-state speed measurement instead of an artificially low average.",
		WhenToTune: "Use -O 2 or -O 3 on high-latency WAN/VPN links where TCP takes 2–3 seconds to reach full speed. Use -O 0 if you explicitly want to include ramp-up time.",
		WatchOut:   "Total elapsed time is (omit + duration), e.g., -O 2 -t 10 runs for 12 seconds total.",
		LinuxEx:    "./netpulse test 10.0.0.5 -O 2 -t 10",
		PSEx:       ".\\netpulse.exe test 10.0.0.5 -O 2 -t 10",
	},
	{
		Key:        "buffer",
		Aliases:    []string{"-l", "--length", "packet-size", "mtu"},
		Category:   "Tuning Options",
		Title:      "Buffer / Packet Length (-l / --length)",
		Short:      "Read/write chunk size for TCP (default 128K) or payload size for UDP (default 1200B).",
		What:       "For TCP, controls how large each socket write/read chunk is (larger = fewer syscalls = faster on 10GbE). For UDP, sets the exact datagram payload size in bytes.",
		Why:        "On UDP, keeping datagrams at 1200 bytes (default) prevents IP fragmentation across 1500-byte Ethernet, VPN, PPPoE, and WireGuard/IPsec tunnels (which often have 1380–1420 byte MTUs).",
		WhenToTune: "Use -l 256K or -l 512K for 10GbE TCP tests. Use -l 160 for VoIP G.711 packet simulation. Use -l 1400 to test MTU/fragmentation edge cases on LAN.",
		WatchOut:   "Setting UDP -l above your path MTU causes IP fragmentation — if any single fragment drops, the whole packet is lost!",
		LinuxEx:    "./netpulse test 10.0.0.5 -l 256K -P 8",
		PSEx:       ".\\netpulse.exe test 10.0.0.5 -l 256K -P 8",
	},
	{
		Key:        "window",
		Aliases:    []string{"-w", "--window", "sockbuf"},
		Category:   "Tuning Options",
		Title:      "TCP/UDP Socket Window Size (-w / --window)",
		Short:      "Hints OS socket send/receive buffer size (e.g. 4M) for high-latency high-speed links.",
		What:       "Requests a specific kernel socket buffer size on both client and server (default 0 = let Linux/Windows auto-tune).",
		Why:        "On long fat networks (high speed + high latency, e.g. 1 Gbps @ 80 ms RTT needs ~10 MB in flight), small OS socket buffers cap throughput.",
		WhenToTune: "Leave at 0 (OS auto-tuning) for most tests. Try -w 4M or -w 8M on 10GbE or intercontinental WAN links.",
		WatchOut:   "Linux caps socket buffers at net.core.rmem_max / wmem_max unless tuned via sysctl.",
		LinuxEx:    "./netpulse test 10.0.0.5 -w 4M -P 8",
		PSEx:       ".\\netpulse.exe test 10.0.0.5 -w 4M -P 8",
	},
	{
		Key:        "latency",
		Aliases:    []string{"rtt", "ping", "--no-latency"},
		Category:   "Quality Metrics",
		Title:      "Latency / RTT (Idle vs Loaded)",
		Short:      "Round-trip response time in milliseconds — both while idle and while the link is busy.",
		What:       "NetPulse automatically measures your baseline Idle RTT (15 quick probes before data starts) AND your Loaded RTT (continuous probes while traffic saturates the link). Disable with --no-latency.",
		Why:        "Bandwidth is how wide the highway is; latency is how long a car takes to make a round trip. Interactive apps (SSH, RDP, Teams, Zoom, DNS, web apps) depend heavily on low latency.",
		WhenToTune: "Keep enabled (default)! Check p95 and Max alongside Avg — occasional latency spikes cause frozen calls even if Avg looks okay.",
		WatchOut:   "Typical healthy Idle RTT: <1 ms (same LAN), 1–10 ms (campus/metro), 10–40 ms (regional WAN), 80–150 ms (transatlantic).",
		LinuxEx:    "./netpulse test 10.0.0.5 --preset bufferbloat",
		PSEx:       ".\\netpulse.exe test 10.0.0.5 --preset bufferbloat",
	},
	{
		Key:        "bufferbloat",
		Aliases:    []string{"bloat", "sqm", "grade"},
		Category:   "Quality Metrics",
		Title:      "Bufferbloat & Grades (A+ to F)",
		Short:      "How much your ping spikes while the connection is busy uploading or downloading.",
		What:       "Bufferbloat happens when routers, modems, or switches hold huge queues of packets instead of pacing them cleanly. NetPulse compares Loaded RTT vs Idle RTT and grades the latency increase:",
		Why:        "It explains the #1 mystery in networking: 'My speed test says 500 Mbps, so why does Teams/Zoom freeze whenever someone uploads a file?!'\n    A+ (<5ms)  |  A (<15ms)  |  B (<30ms)  |  C (<60ms)  |  D (<150ms)  |  F (150ms+)",
		WhenToTune: "Run with --preset bufferbloat or 'netpulse internet' to check your ISP router/firewall.",
		WatchOut:   "Fix C/D/F bufferbloat by enabling SQM (fq_codel / CAKE) or shaping WAN bandwidth to ~90% of actual line rate on your firewall/router.",
		LinuxEx:    "./netpulse test 10.0.0.5 --preset bufferbloat",
		PSEx:       ".\\netpulse.exe test 10.0.0.5 --preset bufferbloat",
	},
	{
		Key:        "jitter",
		Aliases:    []string{"variation"},
		Category:   "Quality Metrics",
		Title:      "Jitter (RFC 3550 Delay Variation)",
		Short:      "How inconsistently packets arrive (in milliseconds).",
		What:       "Jitter measures the variation in arrival spacing between consecutive packets. If one packet takes 10 ms and the next takes 35 ms, jitter is high.",
		Why:        "Voice and video apps rely on packets arriving smoothly every ~20 ms. High jitter forces audio buffers to expand (causing lag) or drop late packets (causing robotic/choppy speech).",
		WhenToTune: "Target < 10 ms jitter for crisp VoIP/Teams/Zoom; < 30 ms maximum tolerable.",
		WatchOut:   "Wi-Fi congestion, overloaded routers, and VPN encryption bursts are the most common sources of jitter.",
		LinuxEx:    "./netpulse test 10.0.0.5 --preset voip",
		PSEx:       ".\\netpulse.exe test 10.0.0.5 --preset voip",
	},
	{
		Key:        "packet-loss",
		Aliases:    []string{"loss", "drops"},
		Category:   "Quality Metrics",
		Title:      "Packet Loss & Out-of-Order Packets",
		Short:      "Percentage of UDP packets that never arrived at the receiver.",
		What:       "NetPulse stamps every UDP packet with an incrementing sequence number so the receiver detects exact missing packets and reordered packets.",
		Why:        "Even 1–2% packet loss dramatically reduces TCP throughput and causes audible dropouts in voice/video calls.",
		WhenToTune: "Healthy wired LAN: 0.00% loss. Acceptable WAN/VoIP: < 0.5–1.0%. Investigate anything > 1%.",
		WatchOut:   "If you request -b 1G over a 100 Mbps link, ~90% packet loss is expected (you're pouring 10x more water than the pipe holds). Lower -b to isolate true link errors.",
		LinuxEx:    "./netpulse test 10.0.0.5 -u -b 25M",
		PSEx:       ".\\netpulse.exe test 10.0.0.5 -u -b 25M",
	},
	{
		Key:        "presets",
		Aliases:    []string{"--preset", "preset"},
		Category:   "Productivity",
		Title:      "Smart Test Presets (--preset)",
		Short:      "One-word profiles so you never have to memorize complex flags.",
		What:       "NetPulse includes 6 built-in profiles:\n    • quick       — 5s, 4 TCP streams, latency check (fast sanity test)\n    • thorough    — 15s, 4 TCP streams, bidirectional + bufferbloat\n    • 10g         — 10s, 8 TCP streams, 256K buffers, 4M socket window\n    • voip        — 10s UDP @ 1 Mbps, 160-byte packets (Teams/SIP voice quality)\n    • video       — 10s UDP @ 25 Mbps, 1200-byte packets (4K/video conferencing)\n    • bufferbloat — 10s TCP download + latency-under-load grading",
		Why:        "You can still override any single flag after a preset (e.g. --preset 10g -t 30).",
		WhenToTune: "Start with --preset quick or --preset thorough whenever you aren't sure which flags to pick.",
		WatchOut:   "Presets are shortcuts — NetPulse prints the exact resolved settings in the test summary.",
		LinuxEx:    "./netpulse test 10.0.0.5 --preset thorough",
		PSEx:       ".\\netpulse.exe test 10.0.0.5 --preset thorough",
	},
	{
		Key:        "firewall",
		Aliases:    []string{"port", "-p", "--port", "ufw"},
		Category:   "Operations",
		Title:      "Ports & Firewall Setup (-p / --port)",
		Short:      "NetPulse uses ONLY ONE port (default 5209 TCP + UDP) for everything.",
		What:       "Control messages, all parallel TCP streams, latency pings, and UDP traffic share a single port (default 5209, distinct from iperf3's 5201).",
		Why:        "No ephemeral data port ranges to open! Open one port on the server machine and you're done.",
		WhenToTune: "Change the port with -p 8443 if 5209 is restricted by network policy.",
		WatchOut:   "Remember to allow BOTH TCP and UDP on the server host if you plan to run UDP tests.",
		LinuxEx:    "sudo ufw allow 5209/tcp && sudo ufw allow 5209/udp",
		PSEx:       "New-NetFirewallRule -DisplayName 'NetPulse' -Direction Inbound -Protocol TCP -LocalPort 5209 -Action Allow",
	},
	{
		Key:        "units",
		Aliases:    []string{"--unit", "mbps", "gbps"},
		Category:   "Display & Reports",
		Title:      "Display Units (--unit)",
		Short:      "Choose how speeds are formatted: auto, Mbps, Gbps, Kbps, or MB/s.",
		What:       "Networking gear uses BITS per second (Mbps/Gbps), while file copy dialogs show BYTES per second (MB/s = Mbps ÷ 8). NetPulse shows both in the summary and lets you lock the table unit.",
		Why:        "Helpful when comparing against Windows Explorer copy speeds (--unit MB/s) or standardizing reports (--unit Mbps).",
		WhenToTune: "Default is 'auto' (switches cleanly between Kbps, Mbps, and Gbps).",
		WatchOut:   "1 Gbps = 1,000 Mbps = 125 MB/s (wire-rate TCP payload is ~940 Mbps ≈ 117.5 MB/s due to Ethernet/IP/TCP headers).",
		LinuxEx:    "./netpulse test 10.0.0.5 --unit MB/s",
		PSEx:       ".\\netpulse.exe test 10.0.0.5 --unit MB/s",
	},
	{
		Key:        "reports",
		Aliases:    []string{"--json", "--csv", "--md", "export"},
		Category:   "Display & Reports",
		Title:      "Exporting Reports (--json, --csv, --md)",
		Short:      "Save structured results to JSON, CSV, or ticket-ready Markdown.",
		What:       "Pass any combination of --json <file>, --csv <file>, or --md <file> to automatically save test results when the run completes.",
		Why:        "Attach Markdown reports directly to incident tickets / Azure DevOps / PRs, open CSVs in Excel for graphs, or ingest JSON into monitoring & CI scripts.",
		WhenToTune: "Works in both 'netpulse test' and 'netpulse internet' modes.",
		WatchOut:   "Combine with --no-color or --plain if redirecting terminal output to a log file.",
		LinuxEx:    "./netpulse test 10.0.0.5 --preset thorough --md report.md --json report.json",
		PSEx:       ".\\netpulse.exe test 10.0.0.5 --preset thorough --md report.md --json report.json",
	},
	{
		Key:        "internet",
		Aliases:    []string{"wan", "isp", "speedtest"},
		Category:   "Modes",
		Title:      "Standalone Internet Speed Test (netpulse internet)",
		Short:      "Test your ISP download, upload, latency, and bufferbloat with NO second server.",
		What:       "Uses parallel HTTPS streams against Cloudflare's global edge (or a custom --url you provide) to measure real-world Internet speed and latency under load.",
		Why:        "Great for testing branch Internet circuits, VPN exit nodes, or home/office broadband straight from Ubuntu CLI or PowerShell without opening a browser.",
		WhenToTune: "Use --download-only for quick checks, or --url https://your-host/test.bin to test against an internal HTTP server.",
		WatchOut:   "Respects HTTP_PROXY / HTTPS_PROXY environment variables automatically.",
		LinuxEx:    "./netpulse internet -t 10 --md isp-check.md",
		PSEx:       ".\\netpulse.exe internet -t 10 --md isp-check.md",
	},
}

// PrintHomeHelp renders the welcoming top-level overview screen.
func PrintHomeHelp(w io.Writer, t ui.Theme) {
	ui.RenderBanner(w, t)
	fmt.Fprintln(w)
	fmt.Fprintf(w, "  %s\n", t.Bold("Like iperf3 — but human-friendly, single-port, cross-platform, with built-in"))
	fmt.Fprintf(w, "  %s\n\n", t.Bold("explanations, live graphs, bufferbloat grading, and plain-English verdicts."))

	fmt.Fprintf(w, "  %s\n", t.BoldCyan("COMMANDS"))
	fmt.Fprintln(w, "  "+t.Rule(72))
	cmds := [][2]string{
		{"netpulse wizard", "Interactive step-by-step guide (easiest way to start!)"},
		{"netpulse server [flags]", "Start a NetPulse listener on this machine (port 5209 TCP+UDP)"},
		{"netpulse test <host> [flags]", "Run a TCP/UDP speed & bufferbloat test to a NetPulse server"},
		{"netpulse internet [flags]", "Run an Internet speed test (no second server needed)"},
		{"netpulse explain [topic]", "Plain-English explanations of every option & metric"},
		{"netpulse examples [topic]", "Ready-to-run copy-paste cookbook (Ubuntu & PowerShell)"},
		{"netpulse version", "Show NetPulse version and build platform"},
	}
	for _, c := range cmds {
		fmt.Fprintf(w, "    %-32s %s\n", t.BoldGreen(c[0]), c[1])
	}

	fmt.Fprintln(w)
	fmt.Fprintf(w, "  %s\n", t.BoldCyan("QUICK START (2 MINUTES)"))
	fmt.Fprintln(w, "  "+t.Rule(72))
	fmt.Fprintf(w, "  %s\n", t.Bold("1) On Machine A (Server — Ubuntu or Windows):"))
	fmt.Fprintf(w, "       Ubuntu:      %s\n", t.Cyan("./netpulse server"))
	fmt.Fprintf(w, "       PowerShell:  %s\n", t.Cyan(".\\netpulse.exe server"))
	fmt.Fprintln(w)
	fmt.Fprintf(w, "  %s\n", t.Bold("2) On Machine B (Client — run a test):"))
	fmt.Fprintf(w, "       Quick test:       %s\n", t.Cyan("netpulse test 10.0.0.5"))
	fmt.Fprintf(w, "       Download test:    %s\n", t.Cyan("netpulse test 10.0.0.5 -R"))
	fmt.Fprintf(w, "       Both directions:  %s\n", t.Cyan("netpulse test 10.0.0.5 --bidir"))
	fmt.Fprintf(w, "       VoIP UDP check:   %s\n", t.Cyan("netpulse test 10.0.0.5 --preset voip"))
	fmt.Fprintf(w, "       Internet speed:   %s\n", t.Cyan("netpulse internet"))

	fmt.Fprintln(w)
	fmt.Fprintf(w, "  %s\n", t.BoldCyan("WANT TO LEARN WHAT ALL OPTIONS MEAN?"))
	fmt.Fprintln(w, "  "+t.Rule(72))
	fmt.Fprintf(w, "    %s %s\n", t.Yellow(t.Arrow()), "Run "+t.Bold("netpulse explain")+" to list all topics, or "+t.Bold("netpulse explain streams"))
	fmt.Fprintf(w, "    %s %s\n", t.Yellow(t.Arrow()), "Run "+t.Bold("netpulse examples")+" for copy-paste Ubuntu & PowerShell recipes")
	fmt.Fprintf(w, "    %s %s\n", t.Yellow(t.Arrow()), "Run "+t.Bold("netpulse test --help")+" for every client flag with explanations")
	fmt.Fprintln(w)
}

// RunExplain displays plain-English explanations for one topic, all topics, or the topic index.
func RunExplain(w io.Writer, t ui.Theme, args []string) {
	ui.RenderBanner(w, t)
	if len(args) == 0 {
		fmt.Fprintln(w)
		fmt.Fprintf(w, "  %s\n", t.Bold("BUILT-IN NETWORKING & OPTIONS GLOSSARY"))
		fmt.Fprintf(w, "  %s\n\n", t.Dim("Run 'netpulse explain <topic>' for a deep dive, or 'netpulse explain all' for everything."))

		var catOrder []string
		byCat := map[string][]explainTopic{}
		for _, top := range explainTopics {
			if _, ok := byCat[top.Category]; !ok {
				catOrder = append(catOrder, top.Category)
			}
			byCat[top.Category] = append(byCat[top.Category], top)
		}
		for idx, cat := range catOrder {
			if idx > 0 {
				fmt.Fprintln(w)
			}
			fmt.Fprintf(w, "  %s\n", t.BoldCyan(strings.ToUpper(cat)))
			fmt.Fprintln(w, "  "+t.Rule(72))
			for _, top := range byCat[cat] {
				fmt.Fprintf(w, "    %-15s %s\n", t.BoldGreen(top.Key), top.Short)
			}
		}
		fmt.Fprintln(w)
		fmt.Fprintf(w, "  %s Try: %s  or  %s\n\n",
			t.Yellow("Tip:"), t.Bold("netpulse explain bufferbloat"), t.Bold("netpulse explain streams"))
		return
	}

	query := strings.ToLower(strings.TrimSpace(args[0]))
	if query == "all" {
		for _, top := range explainTopics {
			printTopicDetail(w, t, top)
		}
		return
	}

	for _, top := range explainTopics {
		if top.Key == query {
			printTopicDetail(w, t, top)
			return
		}
		for _, al := range top.Aliases {
			if strings.ToLower(al) == query || strings.TrimLeft(strings.ToLower(al), "-") == strings.TrimLeft(query, "-") {
				printTopicDetail(w, t, top)
				return
			}
		}
	}

	// Substring fallback search
	var matches []explainTopic
	for _, top := range explainTopics {
		hay := strings.ToLower(top.Key + " " + top.Title + " " + top.Short)
		if strings.Contains(hay, query) {
			matches = append(matches, top)
		}
	}
	if len(matches) == 1 {
		printTopicDetail(w, t, matches[0])
		return
	}
	if len(matches) > 1 {
		fmt.Fprintf(w, "\n  Multiple topics match %q:\n\n", query)
		for _, m := range matches {
			fmt.Fprintf(w, "    %-15s %s\n", t.BoldGreen(m.Key), m.Short)
		}
		fmt.Fprintln(w)
		return
	}

	fmt.Fprintf(w, "\n  %s Unknown explain topic %q.\n", t.Yellow("Note:"), query)
	fmt.Fprintf(w, "  Run %s to see all available topics.\n\n", t.Bold("netpulse explain"))
}

func printTopicDetail(w io.Writer, t ui.Theme, top explainTopic) {
	fmt.Fprintln(w)
	fmt.Fprintf(w, "  %s  %s\n", t.BoldCyan(top.Title), t.Dim("["+top.Category+"]"))
	fmt.Fprintln(w, "  "+t.Rule(72))
	fmt.Fprintf(w, "  %s\n    %s\n\n", t.Bold("What it is:"), top.What)
	fmt.Fprintf(w, "  %s\n    %s\n\n", t.Bold("Why it matters:"), top.Why)
	fmt.Fprintf(w, "  %s\n    %s\n\n", t.Bold("When to use / tune it:"), top.WhenToTune)
	fmt.Fprintf(w, "  %s\n    %s\n\n", t.BoldYellow("Watch out for:"), top.WatchOut)
	fmt.Fprintf(w, "  %s\n", t.Bold("Copy-paste examples:"))
	fmt.Fprintf(w, "    Ubuntu Linux:        %s\n", t.Green(top.LinuxEx))
	fmt.Fprintf(w, "    Windows PowerShell:  %s\n", t.Cyan(top.PSEx))
}

type exampleRecipe struct {
	Category string
	Title    string
	Goal     string
	Linux    string
	PS       string
	Expect   string
}

var exampleRecipes = []exampleRecipe{
	{
		Category: "basics",
		Title:    "1. Start a Server (Target Machine)",
		Goal:     "Listens on port 5209 (TCP + UDP) for incoming client tests.",
		Linux:    "./netpulse server",
		PS:       ".\\netpulse.exe server",
		Expect:   "Prints your machine's IP addresses and ready-to-paste client commands.",
	},
	{
		Category: "basics",
		Title:    "2. Basic Upload Test (Client -> Server)",
		Goal:     "Runs 4 parallel TCP streams for 10s + idle & loaded latency (bufferbloat).",
		Linux:    "./netpulse test 10.0.0.5",
		PS:       ".\\netpulse.exe test 10.0.0.5",
		Expect:   "On 1 Gbps Ethernet, healthy speed is ~920–945 Mbps with <5 ms bufferbloat.",
	},
	{
		Category: "basics",
		Title:    "3. Download Test (Server -> Client)",
		Goal:     "Flips traffic direction with -R to test how fast you can DOWNLOAD from the server.",
		Linux:    "./netpulse test 10.0.0.5 -R",
		PS:       ".\\netpulse.exe test 10.0.0.5 -R",
		Expect:   "Compare Download (-R) vs Upload to spot asymmetric WAN/Wi-Fi/QoS links.",
	},
	{
		Category: "lan",
		Title:    "4. Full-Duplex Bidirectional Test",
		Goal:     "Pushes upload AND download simultaneously to stress switches, firewalls, and cables.",
		Linux:    "./netpulse test 10.0.0.5 --bidir -t 15",
		PS:       ".\\netpulse.exe test 10.0.0.5 --bidir -t 15",
		Expect:   "Full-duplex 1G wired links should hit ~900+ Mbps in BOTH directions at once.",
	},
	{
		Category: "lan",
		Title:    "5. High-Speed 10GbE Tuning Preset",
		Goal:     "Uses 8 streams, 256 KB buffers, and 4 MB socket windows to saturate 10 Gbps links.",
		Linux:    "./netpulse test 10.0.0.5 --preset 10g",
		PS:       ".\\netpulse.exe test 10.0.0.5 --preset 10g",
		Expect:   "Aim for ~9.3–9.4 Gbps wire-rate on 10GbE (check NIC offloading/MTU if lower).",
	},
	{
		Category: "lan",
		Title:    "6. Single-Stream App Speed (SMB / SCP / File Copy)",
		Goal:     "Simulates a single-threaded file transfer and displays speeds in MB/s.",
		Linux:    "./netpulse test 10.0.0.5 -P 1 --unit MB/s",
		PS:       ".\\netpulse.exe test 10.0.0.5 -P 1 --unit MB/s",
		Expect:   "1 Gbps ≈ 117 MB/s max. Much lower than -P 4? You have high RTT / TCP window limits.",
	},
	{
		Category: "udp",
		Title:    "7. VoIP / Microsoft Teams Call Quality Check",
		Goal:     "Sends small 160-byte UDP packets at 1 Mbps to test voice jitter and packet loss.",
		Linux:    "./netpulse test 10.0.0.5 --preset voip",
		PS:       ".\\netpulse.exe test 10.0.0.5 --preset voip",
		Expect:   "Target: 0.00% loss and < 10 ms jitter. Loss > 1% or jitter > 30 ms causes choppy calls.",
	},
	{
		Category: "udp",
		Title:    "8. Custom UDP Bandwidth & Loss Stress Test",
		Goal:     "Tests a 100 Mbps circuit at 95 Mbps UDP to verify zero drops under sustained load.",
		Linux:    "./netpulse test 10.0.0.5 -u -b 95M -t 15",
		PS:       ".\\netpulse.exe test 10.0.0.5 -u -b 95M -t 15",
		Expect:   "0% loss confirms the circuit cleanly passes 95 Mbps; drops reveal policing/congestion.",
	},
	{
		Category: "bufferbloat",
		Title:    "9. Bufferbloat & Gaming/Video Lag Check",
		Goal:     "Saturates download while measuring latency spikes every 120 ms.",
		Linux:    "./netpulse test 10.0.0.5 --preset bufferbloat",
		PS:       ".\\netpulse.exe test 10.0.0.5 --preset bufferbloat",
		Expect:   "Grade A+/A (<15 ms increase) = smooth calls under load; C/D/F = router needs SQM/QoS.",
	},
	{
		Category: "internet",
		Title:    "10. Standalone Internet Speed Test (No Server Needed!)",
		Goal:     "Measures ISP download, upload, idle latency, and bufferbloat from CLI/PowerShell.",
		Linux:    "./netpulse internet",
		PS:       ".\\netpulse.exe internet",
		Expect:   "Works anywhere with HTTPS access (respects HTTP_PROXY / HTTPS_PROXY).",
	},
	{
		Category: "reports",
		Title:    "11. Generate Markdown, CSV & JSON Reports",
		Goal:     "Runs a thorough test and saves ticket-ready Markdown, Excel CSV, and JSON output.",
		Linux:    "./netpulse test 10.0.0.5 --preset thorough --md report.md --csv intervals.csv --json raw.json",
		PS:       ".\\netpulse.exe test 10.0.0.5 --preset thorough --md report.md --csv intervals.csv --json raw.json",
		Expect:   "Creates report.md (paste into wiki/tickets), intervals.csv, and raw.json.",
	},
	{
		Category: "firewall",
		Title:    "12. Open Firewall Port 5209 (Server Machine Only)",
		Goal:     "Allows NetPulse TCP + UDP traffic on the server host.",
		Linux:    "sudo ufw allow 5209/tcp && sudo ufw allow 5209/udp",
		PS:       "New-NetFirewallRule -DisplayName 'NetPulse TCP' -Direction Inbound -Protocol TCP -LocalPort 5209 -Action Allow; New-NetFirewallRule -DisplayName 'NetPulse UDP' -Direction Inbound -Protocol UDP -LocalPort 5209 -Action Allow",
		Expect:   "Only the server needs inbound port 5209 open; clients make outbound connections.",
	},
}

// RunExamples prints the categorized Ubuntu + PowerShell recipe cookbook.
func RunExamples(w io.Writer, t ui.Theme, args []string) {
	ui.RenderBanner(w, t)
	filter := "all"
	if len(args) > 0 {
		filter = strings.ToLower(strings.TrimSpace(args[0]))
	}
	fmt.Fprintln(w)
	fmt.Fprintf(w, "  %s\n", t.Bold("NETPULSE COPY-PASTE COOKBOOK (UBUNTU LINUX & WINDOWS POWERSHELL)"))
	fmt.Fprintf(w, "  %s\n", t.Dim("Filter by category: basics | lan | udp | bufferbloat | internet | reports | firewall | all"))

	shown := 0
	for _, r := range exampleRecipes {
		if filter != "all" && r.Category != filter {
			haystack := strings.ToLower(r.Title + " " + r.Goal + " " + r.Linux + " " + r.Expect)
			if !strings.Contains(haystack, filter) {
				continue
			}
		}
		shown++
		fmt.Fprintln(w)
		fmt.Fprintf(w, "  %s  %s\n", t.BoldCyan(r.Title), t.Dim("["+r.Category+"]"))
		fmt.Fprintf(w, "  %s\n", r.Goal)
		fmt.Fprintf(w, "    Ubuntu:      %s\n", t.Green(r.Linux))
		fmt.Fprintf(w, "    PowerShell:  %s\n", t.Cyan(r.PS))
		fmt.Fprintf(w, "    %s %s\n", t.Dim("What to look for:"), t.Dim(r.Expect))
	}

	if shown == 0 {
		fmt.Fprintf(w, "\n  %s No examples in category %q. Try: basics, lan, udp, bufferbloat, internet, reports, firewall, all.\n",
			t.Yellow("Note:"), filter)
	}
	fmt.Fprintln(w)
}

// ApplyPreset fills TestConfig fields from a named preset before explicit flag overrides.
func ApplyPreset(name string, cfg *protocol.TestConfig) error {
	p := strings.ToLower(strings.TrimSpace(name))
	if p == "" {
		return nil
	}
	cfg.Preset = p
	switch p {
	case "quick":
		cfg.Protocol = protocol.ProtoTCP
		cfg.Direction = protocol.DirUpload
		cfg.Streams = 4
		cfg.DurationSec = 5
		cfg.OmitSec = 1
		cfg.MeasureLatency = true
	case "thorough":
		cfg.Protocol = protocol.ProtoTCP
		cfg.Direction = protocol.DirBidir
		cfg.Streams = 4
		cfg.DurationSec = 15
		cfg.OmitSec = 1
		cfg.MeasureLatency = true
	case "10g", "10gbe", "fast":
		cfg.Protocol = protocol.ProtoTCP
		cfg.Direction = protocol.DirUpload
		cfg.Streams = 8
		cfg.DurationSec = 10
		cfg.OmitSec = 1
		cfg.BufferBytes = 256 * 1024
		cfg.WindowBytes = 4 * 1024 * 1024
		cfg.MeasureLatency = true
	case "voip", "voice", "teams":
		cfg.Protocol = protocol.ProtoUDP
		cfg.Direction = protocol.DirBidir
		cfg.Streams = 1
		cfg.DurationSec = 10
		cfg.OmitSec = 0
		cfg.BitrateBps = 1_000_000 // 1 Mbps
		cfg.UDPPacketBytes = 160   // G.711-like voice packet size
		cfg.MeasureLatency = true
	case "video", "stream":
		cfg.Protocol = protocol.ProtoUDP
		cfg.Direction = protocol.DirDownload
		cfg.Streams = 1
		cfg.DurationSec = 10
		cfg.OmitSec = 0
		cfg.BitrateBps = 25_000_000 // 25 Mbps 4K stream
		cfg.UDPPacketBytes = 1200
		cfg.MeasureLatency = true
	case "bufferbloat", "bloat":
		cfg.Protocol = protocol.ProtoTCP
		cfg.Direction = protocol.DirDownload
		cfg.Streams = 4
		cfg.DurationSec = 10
		cfg.OmitSec = 1
		cfg.MeasureLatency = true
	default:
		return fmt.Errorf("unknown preset %q (available: quick, thorough, 10g, voip, video, bufferbloat)", name)
	}
	return nil
}
