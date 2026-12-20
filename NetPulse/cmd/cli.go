package cmd

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
	"time"

	"netpulse/internal/engine"
	"netpulse/internal/protocol"
	"netpulse/internal/report"
	"netpulse/internal/ui"
)

// Execute is the main CLI entry point. Returns process exit code.
func Execute(args []string) int {
	// Extract global style flags early so help/errors respect them
	noColor := hasFlag(args, "--no-color")
	plain := hasFlag(args, "--plain")
	t := ui.NewTheme(noColor, plain)

	if len(args) == 0 {
		PrintHomeHelp(os.Stdout, t)
		return 0
	}

	sub := strings.ToLower(args[0])
	rest := args[1:]

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	switch sub {
	case "-h", "--help", "help":
		if len(rest) > 0 {
			return Execute([]string{rest[0], "--help"})
		}
		PrintHomeHelp(os.Stdout, t)
		return 0

	case "version", "-v", "--version":
		fmt.Printf("NetPulse %s (%s/%s)\n", protocol.Version, runtime.GOOS, runtime.GOARCH)
		return 0

	case "explain", "glossary", "learn":
		RunExplain(os.Stdout, t, rest)
		return 0

	case "examples", "cookbook", "ex":
		RunExamples(os.Stdout, t, rest)
		return 0

	case "wizard", "interactive", "guide":
		return RunWizard(ctx, defaultStdin(), os.Stdout, t)

	case "server", "listen", "-s":
		return runServerCmd(ctx, os.Stdout, t, rest)

	case "test", "client", "run", "-c":
		return runTestCmd(ctx, os.Stdout, t, rest)

	case "internet", "wan", "isp", "speedtest":
		return runInternetCmd(ctx, os.Stdout, t, rest)

	default:
		// Convenience: if user runs `netpulse 10.0.0.5 ...` (looks like a host/IP without typing 'test')
		if !strings.HasPrefix(sub, "-") && (net.ParseIP(args[0]) != nil || strings.Contains(args[0], ".") || args[0] == "localhost") {
			return runTestCmd(ctx, os.Stdout, t, args)
		}
		fmt.Fprintf(os.Stderr, "%s Unknown command %q.\n\n", t.BoldRed("Error:"), args[0])
		fmt.Fprintf(os.Stderr, "Did you mean one of these?\n")
		fmt.Fprintf(os.Stderr, "  netpulse wizard           %s\n", t.Dim("(interactive step-by-step mode)"))
		fmt.Fprintf(os.Stderr, "  netpulse server           %s\n", t.Dim("(start listening on port 5209)"))
		fmt.Fprintf(os.Stderr, "  netpulse test <host>      %s\n", t.Dim("(test speed to a server)"))
		fmt.Fprintf(os.Stderr, "  netpulse internet         %s\n", t.Dim("(standalone Internet speed test)"))
		fmt.Fprintf(os.Stderr, "  netpulse explain [topic]  %s\n", t.Dim("(learn what every option means)"))
		fmt.Fprintf(os.Stderr, "  netpulse examples         %s\n", t.Dim("(copy-paste Ubuntu & PowerShell recipes)"))
		return 2
	}
}

func runServerCmd(ctx context.Context, w io.Writer, t ui.Theme, args []string) int {
	fs := flag.NewFlagSet("server", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	var (
		port    int
		bind    string
		oneOff  bool
		noColor bool
		plain   bool
		help    bool
	)
	fs.IntVar(&port, "p", protocol.DefaultPort, "")
	fs.IntVar(&port, "port", protocol.DefaultPort, "")
	fs.StringVar(&bind, "bind", "", "")
	fs.BoolVar(&oneOff, "1", false, "")
	fs.BoolVar(&oneOff, "one-off", false, "")
	fs.BoolVar(&noColor, "no-color", false, "")
	fs.BoolVar(&plain, "plain", false, "")
	fs.BoolVar(&help, "h", false, "")
	fs.BoolVar(&help, "help", false, "")

	if err := fs.Parse(args); err != nil {
		fmt.Fprintf(os.Stderr, "%s %v\nRun 'netpulse server --help' for options.\n", t.BoldRed("Error:"), err)
		return 2
	}
	if help {
		printServerHelp(w, t)
		return 0
	}
	return runServerMode(ctx, w, t, bind, port, oneOff)
}

func runServerMode(ctx context.Context, w io.Writer, t ui.Theme, bind string, port int, oneOff bool) int {
	ui.RenderBanner(w, t)
	fmt.Fprintln(w)
	fmt.Fprintf(w, "  %s  Listening on port %s (TCP + UDP, single port!)\n",
		t.BoldGreen("SERVER READY"), t.BoldCyan(fmt.Sprintf("%d", port)))

	ips := discoverLocalIPs()
	if len(ips) > 0 {
		fmt.Fprintf(w, "  %s  %s\n", t.Dim("Local IP(s):"), strings.Join(ips, ", "))
		sampleIP := ips[0]
		portFlag := ""
		if port != protocol.DefaultPort {
			portFlag = fmt.Sprintf(" -p %d", port)
		}
		fmt.Fprintln(w)
		fmt.Fprintf(w, "  %s\n", t.Bold("Run this on your OTHER machine to test against this server:"))
		fmt.Fprintf(w, "    Ubuntu Linux:        %s\n", t.Green(fmt.Sprintf("./netpulse test %s%s", sampleIP, portFlag)))
		fmt.Fprintf(w, "    Windows PowerShell:  %s\n", t.Cyan(fmt.Sprintf(".\\netpulse.exe test %s%s", sampleIP, portFlag)))
	}

	fmt.Fprintln(w)
	fmt.Fprintf(w, "  %s\n", t.Dim("Firewall reminder (if client times out):"))
	if runtime.GOOS == "windows" {
		fmt.Fprintf(w, "    %s\n", t.Dim(fmt.Sprintf("New-NetFirewallRule -DisplayName 'NetPulse' -Direction Inbound -Protocol TCP -LocalPort %d -Action Allow", port)))
	} else {
		fmt.Fprintf(w, "    %s\n", t.Dim(fmt.Sprintf("sudo ufw allow %d/tcp && sudo ufw allow %d/udp", port, port)))
	}
	fmt.Fprintln(w)
	fmt.Fprintf(w, "  %s\n", t.Dim("Press Ctrl+C to stop the server."))
	fmt.Fprintln(w, "  "+t.Rule(72))

	srv := engine.NewServer(engine.ServerConfig{
		BindAddr: bind,
		Port:     port,
		OneOff:   oneOff,
		OnEvent: func(msg string) {
			fmt.Fprintf(w, "  %s  %s\n", t.Dim(time.Now().Format("15:04:05")), msg)
		},
	})

	if err := srv.ListenAndServe(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "\n  %s %v\n", t.BoldRed("Server error:"), err)
		return 1
	}
	fmt.Fprintf(w, "\n  %s\n", t.Dim("Server stopped cleanly."))
	return 0
}

func runTestCmd(ctx context.Context, w io.Writer, t ui.Theme, args []string) int {
	// Reorder args so flags can appear BEFORE or AFTER the target host!
	reordered := reorderFlagsFirst(args, map[string]bool{
		"-p": true, "--port": true,
		"-t": true, "--time": true,
		"-P": true, "--streams": true,
		"-b": true, "--bitrate": true,
		"-l": true, "--length": true,
		"-w": true, "--window": true,
		"-O": true, "--omit": true,
		"-i": true, "--interval": true,
		"--unit": true, "--preset": true,
		"--json": true, "--csv": true, "--md": true, "--markdown": true,
	})

	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	var (
		port       int
		durSec     int
		streams    int
		udp        bool
		reverse    bool
		bidir      bool
		bitrateStr string
		lengthStr  string
		windowStr  string
		omitSec    int
		intervalS  float64
		unit       string
		preset     string
		noLatency  bool
		jsonPath   string
		csvPath    string
		mdPath     string
		noColor    bool
		plain      bool
		help       bool
	)

	fs.IntVar(&port, "p", protocol.DefaultPort, "")
	fs.IntVar(&port, "port", protocol.DefaultPort, "")
	fs.IntVar(&durSec, "t", 0, "")
	fs.IntVar(&durSec, "time", 0, "")
	fs.IntVar(&streams, "P", 0, "")
	fs.IntVar(&streams, "streams", 0, "")
	fs.BoolVar(&udp, "u", false, "")
	fs.BoolVar(&udp, "udp", false, "")
	fs.BoolVar(&reverse, "R", false, "")
	fs.BoolVar(&reverse, "reverse", false, "")
	fs.BoolVar(&bidir, "bidir", false, "")
	fs.StringVar(&bitrateStr, "b", "", "")
	fs.StringVar(&bitrateStr, "bitrate", "", "")
	fs.StringVar(&lengthStr, "l", "", "")
	fs.StringVar(&lengthStr, "length", "", "")
	fs.StringVar(&windowStr, "w", "", "")
	fs.StringVar(&windowStr, "window", "", "")
	fs.IntVar(&omitSec, "O", -1, "")
	fs.IntVar(&omitSec, "omit", -1, "")
	fs.Float64Var(&intervalS, "i", 1.0, "")
	fs.Float64Var(&intervalS, "interval", 1.0, "")
	fs.StringVar(&unit, "unit", "auto", "")
	fs.StringVar(&preset, "preset", "", "")
	fs.BoolVar(&noLatency, "no-latency", false, "")
	fs.StringVar(&jsonPath, "json", "", "")
	fs.StringVar(&csvPath, "csv", "", "")
	fs.StringVar(&mdPath, "md", "", "")
	fs.StringVar(&mdPath, "markdown", "", "")
	fs.BoolVar(&noColor, "no-color", false, "")
	fs.BoolVar(&plain, "plain", false, "")
	fs.BoolVar(&help, "h", false, "")
	fs.BoolVar(&help, "help", false, "")

	if err := fs.Parse(reordered); err != nil {
		fmt.Fprintf(os.Stderr, "%s %v\nRun 'netpulse test --help' to see all options with explanations.\n", t.BoldRed("Error:"), err)
		return 2
	}
	if help {
		printTestHelp(w, t)
		return 0
	}

	pos := fs.Args()
	if len(pos) == 0 {
		fmt.Fprintf(os.Stderr, "%s Missing target server hostname or IP.\n\n", t.BoldRed("Error:"))
		fmt.Fprintf(os.Stderr, "Usage:  netpulse test <server-ip-or-host> [options]\n")
		fmt.Fprintf(os.Stderr, "Example: netpulse test 10.0.0.5 --preset thorough\n")
		fmt.Fprintf(os.Stderr, "Or run:  netpulse wizard   (interactive guided mode)\n")
		return 2
	}

	cfg := protocol.TestConfig{
		Target:         pos[0],
		Port:           port,
		Protocol:       protocol.ProtoTCP,
		Direction:      protocol.DirUpload,
		Streams:        4,
		DurationSec:    10,
		OmitSec:        1,
		IntervalMs:     int(intervalS * 1000),
		BufferBytes:    128 * 1024,
		MeasureLatency: true,
		Unit:           unit,
	}

	if preset != "" {
		if err := ApplyPreset(preset, &cfg); err != nil {
			fmt.Fprintf(os.Stderr, "%s %v\n", t.BoldRed("Error:"), err)
			return 2
		}
	}

	// Apply explicit flag overrides on top of defaults / preset
	if udp {
		cfg.Protocol = protocol.ProtoUDP
		if omitSec < 0 && preset == "" {
			cfg.OmitSec = 0
		}
		if streams == 0 && preset == "" {
			cfg.Streams = 1
		}
	}
	if bidir {
		cfg.Direction = protocol.DirBidir
	} else if reverse {
		cfg.Direction = protocol.DirDownload
	}
	if durSec > 0 {
		cfg.DurationSec = durSec
	}
	if streams > 0 {
		cfg.Streams = streams
	}
	if omitSec >= 0 {
		cfg.OmitSec = omitSec
	}
	if noLatency {
		cfg.MeasureLatency = false
	}
	if bitrateStr != "" {
		bps, err := protocol.ParseBitrate(bitrateStr)
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s %v\n", t.BoldRed("Error:"), err)
			return 2
		}
		cfg.BitrateBps = bps
	}
	if lengthStr != "" {
		n, err := protocol.ParseBytes(lengthStr)
		if err != nil || n <= 0 {
			fmt.Fprintf(os.Stderr, "%s %v\n", t.BoldRed("Error:"), err)
			return 2
		}
		if cfg.Protocol == protocol.ProtoUDP {
			cfg.UDPPacketBytes = n
		} else {
			cfg.BufferBytes = n
		}
	}
	if windowStr != "" {
		n, err := protocol.ParseBytes(windowStr)
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s %v\n", t.BoldRed("Error:"), err)
			return 2
		}
		cfg.WindowBytes = n
	}
	if cfg.IntervalMs < 200 {
		cfg.IntervalMs = 200
	}

	return executeClientTest(ctx, w, t, cfg, jsonPath, csvPath, mdPath)
}

func executeClientTest(ctx context.Context, w io.Writer, t ui.Theme, cfg protocol.TestConfig, jsonPath, csvPath, mdPath string) int {
	ui.RenderBanner(w, t)

	headerPrinted := false
	var maxSeen float64

	res, err := engine.RunClientTest(ctx, cfg, engine.ClientCallbacks{
		OnPhase: func(phase string) {
			fmt.Fprintf(w, "  %s %s\n", t.Cyan(t.Arrow()), phase)
		},
		OnServer: func(info protocol.EndpointInfo) {
			fmt.Fprintf(w, "  %s Connected to %s (%s/%s, NetPulse %s)\n",
				t.Green("✓"), t.Bold(info.Hostname), info.OS, info.Arch, info.Version)
		},
		OnInterval: func(iv protocol.IntervalStat) {
			if !headerPrinted {
				ui.RenderIntervalHeader(w, t, cfg)
				headerPrinted = true
			}
			ui.RenderIntervalRow(w, t, cfg, iv, &maxSeen)
		},
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "\n  %s %v\n\n", t.BoldRed("Test failed:"), err)
		return 1
	}

	ui.RenderSummary(w, t, res)
	writeExports(w, t, res, jsonPath, csvPath, mdPath)
	return 0
}

func runInternetCmd(ctx context.Context, w io.Writer, t ui.Theme, args []string) int {
	fs := flag.NewFlagSet("internet", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	var (
		durSec       int
		streams      int
		downloadOnly bool
		downURL      string
		upURL        string
		noLatency    bool
		insecure     bool
		unit         string
		jsonPath     string
		csvPath      string
		mdPath       string
		noColor      bool
		plain        bool
		help         bool
	)
	fs.IntVar(&durSec, "t", 8, "")
	fs.IntVar(&durSec, "time", 8, "")
	fs.IntVar(&streams, "P", 4, "")
	fs.IntVar(&streams, "streams", 4, "")
	fs.BoolVar(&downloadOnly, "download-only", false, "")
	fs.StringVar(&downURL, "url", "", "")
	fs.StringVar(&upURL, "upload-url", "", "")
	fs.BoolVar(&noLatency, "no-latency", false, "")
	fs.BoolVar(&insecure, "insecure", false, "")
	fs.StringVar(&unit, "unit", "auto", "")
	fs.StringVar(&jsonPath, "json", "", "")
	fs.StringVar(&csvPath, "csv", "", "")
	fs.StringVar(&mdPath, "md", "", "")
	fs.StringVar(&mdPath, "markdown", "", "")
	fs.BoolVar(&noColor, "no-color", false, "")
	fs.BoolVar(&plain, "plain", false, "")
	fs.BoolVar(&help, "h", false, "")
	fs.BoolVar(&help, "help", false, "")

	if err := fs.Parse(args); err != nil {
		fmt.Fprintf(os.Stderr, "%s %v\nRun 'netpulse internet --help' for options.\n", t.BoldRed("Error:"), err)
		return 2
	}
	if help {
		printInternetHelp(w, t)
		return 0
	}

	cfg := engine.InternetConfig{
		DownloadURL:    downURL,
		UploadURL:      upURL,
		Streams:        streams,
		DurationSec:    durSec,
		DownloadOnly:   downloadOnly,
		MeasureLatency: !noLatency,
		Unit:           unit,
		InsecureTLS:    insecure,
	}
	return executeInternetTest(ctx, w, t, cfg, jsonPath, csvPath, mdPath)
}

func executeInternetTest(ctx context.Context, w io.Writer, t ui.Theme, cfg engine.InternetConfig, jsonPath, csvPath, mdPath string) int {
	ui.RenderBanner(w, t)

	headerPrinted := false
	var maxSeen float64
	displayCfg := protocol.TestConfig{
		Mode:      "internet",
		Protocol:  "https",
		Direction: protocol.DirBidir,
		Unit:      cfg.Unit,
	}

	res, err := engine.RunInternetTest(ctx, cfg, engine.ClientCallbacks{
		OnPhase: func(phase string) {
			fmt.Fprintf(w, "\n  %s %s\n", t.Cyan(t.Arrow()), phase)
			headerPrinted = false
			maxSeen = 0
		},
		OnInterval: func(iv protocol.IntervalStat) {
			if !headerPrinted {
				ui.RenderIntervalHeader(w, t, displayCfg)
				headerPrinted = true
			}
			ui.RenderIntervalRow(w, t, displayCfg, iv, &maxSeen)
		},
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "\n  %s %v\n\n", t.BoldRed("Internet test failed:"), err)
		return 1
	}

	ui.RenderSummary(w, t, res)
	writeExports(w, t, res, jsonPath, csvPath, mdPath)
	return 0
}

func writeExports(w io.Writer, t ui.Theme, res *protocol.TestResult, jsonPath, csvPath, mdPath string) {
	if jsonPath != "" {
		if err := report.ExportJSON(jsonPath, res); err != nil {
			fmt.Fprintf(os.Stderr, "  %s Could not write JSON %s: %v\n", t.BoldRed("Export error:"), jsonPath, err)
		} else {
			fmt.Fprintf(w, "  %s Saved JSON report     -> %s\n", t.Green("✓"), t.Bold(jsonPath))
		}
	}
	if csvPath != "" {
		if err := report.ExportCSV(csvPath, res); err != nil {
			fmt.Fprintf(os.Stderr, "  %s Could not write CSV %s: %v\n", t.BoldRed("Export error:"), csvPath, err)
		} else {
			fmt.Fprintf(w, "  %s Saved CSV intervals   -> %s\n", t.Green("✓"), t.Bold(csvPath))
		}
	}
	if mdPath != "" {
		if err := report.ExportMarkdown(mdPath, res); err != nil {
			fmt.Fprintf(os.Stderr, "  %s Could not write Markdown %s: %v\n", t.BoldRed("Export error:"), mdPath, err)
		} else {
			fmt.Fprintf(w, "  %s Saved Markdown report -> %s\n", t.Green("✓"), t.Bold(mdPath))
		}
	}
}

func printServerHelp(w io.Writer, t ui.Theme) {
	ui.RenderBanner(w, t)
	fmt.Fprintf(w, "\n  %s\n", t.BoldCyan("USAGE:  netpulse server [options]"))
	fmt.Fprintf(w, "  %s\n\n", t.Dim("Starts a listener accepting TCP, UDP, and latency probes on a single port."))
	rows := [][3]string{
		{"-p, --port <num>", "5209", "Port to listen on for both TCP and UDP traffic"},
		{"--bind <ip>", "(all)", "Bind only to a specific local IP / interface"},
		{"-1, --one-off", "false", "Accept one client test and then exit automatically"},
		{"--no-color", "false", "Disable ANSI terminal colors"},
		{"--plain", "false", "Use plain ASCII characters (no Unicode box/bars)"},
	}
	printOptionTable(w, t, rows)
	fmt.Fprintf(w, "\n  %s\n", t.Bold("Examples:"))
	fmt.Fprintf(w, "    Ubuntu:      %s\n", t.Green("./netpulse server"))
	fmt.Fprintf(w, "    PowerShell:  %s\n\n", t.Cyan(".\\netpulse.exe server -p 5209"))
}

func printTestHelp(w io.Writer, t ui.Theme) {
	ui.RenderBanner(w, t)
	fmt.Fprintf(w, "\n  %s\n", t.BoldCyan("USAGE:  netpulse test <server-ip-or-host> [options]"))
	fmt.Fprintf(w, "  %s\n\n", t.Dim("Tip: Options can be placed before OR after the server IP! Run 'netpulse explain <topic>' for deep dives."))

	rows := [][3]string{
		{"--preset <name>", "(none)", "One-word profile: quick | thorough | 10g | voip | video | bufferbloat"},
		{"-p, --port <num>", "5209", "Server port (TCP + UDP share this single port)"},
		{"-t, --time <sec>", "10", "Measurement duration in seconds"},
		{"-O, --omit <sec>", "1 (TCP)", "Warmup seconds excluded from average (avoids TCP slow-start skew)"},
		{"-P, --streams <n>", "4 (TCP)", "Parallel connections (1=single app, 4=general, 8+=10GbE/WAN)"},
		{"-R, --reverse", "false", "Download mode: server sends -> client receives"},
		{"--bidir", "false", "Bidirectional: simultaneous upload + download full-duplex test"},
		{"-u, --udp", "false", "Use UDP instead of TCP (measures jitter, packet loss & out-of-order)"},
		{"-b, --bitrate <r>", "0 / 10M", "Target/limit bitrate (e.g. 50M, 1G, 500K). Default: unlimited TCP, 10M UDP"},
		{"-l, --length <sz>", "128K/1200", "TCP buffer size (e.g. 256K) or UDP packet payload bytes (e.g. 160, 1200)"},
		{"-w, --window <sz>", "auto", "Socket buffer window hint (e.g. 4M) for high-latency fast links"},
		{"-i, --interval <s>", "1.0", "Live reporting interval in seconds (e.g. 0.5, 1, 2)"},
		{"--no-latency", "false", "Skip idle & loaded RTT (bufferbloat) measurements"},
		{"--unit <unit>", "auto", "Display unit: auto | Mbps | Gbps | Kbps | MB/s"},
		{"--json <file>", "", "Export full structured test results to JSON"},
		{"--csv <file>", "", "Export per-interval metrics to CSV (Excel-ready)"},
		{"--md <file>", "", "Export a clean Markdown report (ticket/wiki-ready)"},
		{"--no-color / --plain", "false", "Disable colors or use ASCII-only bars/sparklines"},
	}
	printOptionTable(w, t, rows)
	fmt.Fprintf(w, "\n  %s\n", t.Bold("Quick Examples:"))
	fmt.Fprintf(w, "    %s\n", t.Green("./netpulse test 10.0.0.5 --preset thorough --md report.md"))
	fmt.Fprintf(w, "    %s\n\n", t.Cyan(".\\netpulse.exe test 10.0.0.5 -R -P 8 -t 15"))
}

func printInternetHelp(w io.Writer, t ui.Theme) {
	ui.RenderBanner(w, t)
	fmt.Fprintf(w, "\n  %s\n", t.BoldCyan("USAGE:  netpulse internet [options]"))
	fmt.Fprintf(w, "  %s\n\n", t.Dim("Runs a standalone Internet speed & bufferbloat test over HTTPS (no second server needed)."))
	rows := [][3]string{
		{"-t, --time <sec>", "8", "Seconds per direction (download, then upload)"},
		{"-P, --streams <n>", "4", "Parallel HTTPS streams"},
		{"--download-only", "false", "Skip upload phase (faster check)"},
		{"--url <https://..>", "Cloudflare", "Custom HTTP/HTTPS download test URL"},
		{"--upload-url <..>", "Cloudflare", "Custom HTTP/HTTPS upload POST URL"},
		{"--no-latency", "false", "Skip idle & loaded RTT (bufferbloat) probing"},
		{"--insecure", "false", "Allow self-signed TLS certs on internal custom --url endpoints"},
		{"--unit <unit>", "auto", "Display unit: auto | Mbps | Gbps | Kbps | MB/s"},
		{"--json/--csv/--md", "", "Export results to JSON, CSV, or Markdown"},
	}
	printOptionTable(w, t, rows)
	fmt.Fprintf(w, "\n  %s\n", t.Bold("Examples:"))
	fmt.Fprintf(w, "    Ubuntu:      %s\n", t.Green("./netpulse internet -t 10 --md isp.md"))
	fmt.Fprintf(w, "    PowerShell:  %s\n\n", t.Cyan(".\\netpulse.exe internet --download-only"))
}

func printOptionTable(w io.Writer, t ui.Theme, rows [][3]string) {
	fmt.Fprintf(w, "  %-20s  %-10s  %s\n", t.Bold("OPTION"), t.Bold("DEFAULT"), t.Bold("WHAT IT DOES"))
	fmt.Fprintln(w, "  "+t.Rule(72))
	for _, r := range rows {
		fmt.Fprintf(w, "  %-20s  %-10s  %s\n", t.BoldGreen(fmt.Sprintf("%-20s", r[0])), t.Dim(fmt.Sprintf("%-10s", r[1])), r[2])
	}
}

// reorderFlagsFirst lets users put flags before OR after positional arguments (e.g. `netpulse test 10.0.0.5 -R -P 8`).
func reorderFlagsFirst(args []string, takesValue map[string]bool) []string {
	var flags []string
	var pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			pos = append(pos, args[i+1:]...)
			break
		}
		if strings.HasPrefix(a, "-") && a != "-" {
			flags = append(flags, a)
			if !strings.Contains(a, "=") && takesValue[a] && i+1 < len(args) {
				i++
				flags = append(flags, args[i])
			}
		} else {
			pos = append(pos, a)
		}
	}
	return append(flags, pos...)
}

func hasFlag(args []string, target string) bool {
	for _, a := range args {
		if a == target {
			return true
		}
	}
	return false
}

func discoverLocalIPs() []string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var ips []string
	for _, iface := range ifaces {
		if (iface.Flags&net.FlagUp) == 0 || (iface.Flags&net.FlagLoopback) != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			var ip net.IP
			switch v := a.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if ip == nil || ip.IsLoopback() {
				continue
			}
			if ip4 := ip.To4(); ip4 != nil {
				ips = append(ips, ip4.String())
			}
		}
	}
	return ips
}
