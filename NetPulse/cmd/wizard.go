package cmd

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"netpulse/internal/engine"
	"netpulse/internal/protocol"
	"netpulse/internal/ui"
)

// RunWizard guides the user interactively through setting up and running a test or server,
// explaining each option along the way and printing the equivalent CLI command.
func RunWizard(ctx context.Context, r io.Reader, w io.Writer, t ui.Theme) int {
	ui.RenderBanner(w, t)
	sc := bufio.NewScanner(r)

	ask := func(prompt, help, def string) string {
		if help != "" {
			fmt.Fprintf(w, "  %s\n", t.Dim(help))
		}
		if def != "" {
			fmt.Fprintf(w, "  %s [%s]: ", t.Bold(prompt), t.Cyan(def))
		} else {
			fmt.Fprintf(w, "  %s: ", t.Bold(prompt))
		}
		if !sc.Scan() {
			return def
		}
		ans := strings.TrimSpace(sc.Text())
		if ans == "" {
			return def
		}
		return ans
	}

	fmt.Fprintln(w)
	fmt.Fprintf(w, "  %s\n", t.BoldCyan("INTERACTIVE GUIDED WIZARD"))
	fmt.Fprintf(w, "  %s\n\n", t.Dim("Press Enter at any prompt to accept the recommended [default]."))

	fmt.Fprintf(w, "  %s\n", t.Bold("What would you like to do?"))
	fmt.Fprintf(w, "    %s  Test speed against another machine running NetPulse (LAN / WAN / VPN)\n", t.BoldGreen("1)"))
	fmt.Fprintf(w, "    %s  Start a NetPulse Listener Server on THIS machine\n", t.BoldGreen("2)"))
	fmt.Fprintf(w, "    %s  Run a standalone Internet Speed Test (no second server needed)\n", t.BoldGreen("3)"))
	fmt.Fprintf(w, "    %s  Learn what options & metrics mean (built-in glossary)\n", t.BoldGreen("4)"))
	fmt.Fprintf(w, "    %s  View copy-paste examples (Ubuntu & PowerShell)\n\n", t.BoldGreen("5)"))

	choice := ask("Choose an option (1-5)", "", "1")
	fmt.Fprintln(w)

	switch choice {
	case "2":
		portStr := ask("Listening port", "Both TCP and UDP listen on this single port (default 5209).", strconv.Itoa(protocol.DefaultPort))
		port, err := strconv.Atoi(portStr)
		if err != nil || port <= 0 || port > 65535 {
			port = protocol.DefaultPort
		}
		oneOffAns := ask("Stop automatically after 1 test? (y/N)", "Choose 'n' to keep listening for multiple tests (press Ctrl+C to stop).", "n")
		oneOff := strings.HasPrefix(strings.ToLower(oneOffAns), "y")

		cmdArgs := fmt.Sprintf("server -p %d", port)
		if oneOff {
			cmdArgs += " --one-off"
		}
		printEquivalentCommand(w, t, cmdArgs)
		return runServerMode(ctx, w, t, "", port, oneOff)

	case "3":
		durStr := ask("Test duration per direction (seconds)", "8–10 seconds gives an accurate ISP average without burning excessive data.", "8")
		dur, err := strconv.Atoi(durStr)
		if err != nil || dur <= 0 {
			dur = 8
		}
		dlOnlyAns := ask("Download only? (y/N)", "Choose 'n' to test BOTH Download and Upload plus Bufferbloat.", "n")
		dlOnly := strings.HasPrefix(strings.ToLower(dlOnlyAns), "y")
		mdPath := ask("Save Markdown report to file? (optional, press Enter to skip)", "Example: internet-report.md", "")

		cmdArgs := fmt.Sprintf("internet -t %d", dur)
		if dlOnly {
			cmdArgs += " --download-only"
		}
		if mdPath != "" {
			cmdArgs += " --md " + mdPath
		}
		printEquivalentCommand(w, t, cmdArgs)

		return executeInternetTest(ctx, w, t, engine.InternetConfig{
			Streams:        4,
			DurationSec:    dur,
			DownloadOnly:   dlOnly,
			MeasureLatency: true,
			Unit:           "auto",
		}, "", "", mdPath)

	case "4":
		topic := ask("Topic to explain (or press Enter to list all topics)", "Examples: bufferbloat, streams, udp, bidir, firewall, all", "")
		if topic == "" {
			RunExplain(w, t, nil)
		} else {
			RunExplain(w, t, []string{topic})
		}
		return 0

	case "5":
		cat := ask("Example category (or 'all')", "Categories: basics, lan, udp, bufferbloat, internet, reports, firewall, all", "all")
		RunExamples(w, t, []string{cat})
		return 0

	default:
		// Client test wizard
		host := ask("Target server IP or hostname", "Make sure 'netpulse server' is running on that machine first.", "127.0.0.1")
		portStr := ask("Server port", "Must match the port used by 'netpulse server' (default 5209).", strconv.Itoa(protocol.DefaultPort))
		port, err := strconv.Atoi(portStr)
		if err != nil || port <= 0 || port > 65535 {
			port = protocol.DefaultPort
		}

		fmt.Fprintln(w)
		fmt.Fprintf(w, "  %s\n", t.Bold("Choose a test style:"))
		fmt.Fprintf(w, "    %s  Quick TCP test (5s, 4 streams, upload + bufferbloat)\n", t.BoldGreen("1)"))
		fmt.Fprintf(w, "    %s  Thorough Bidirectional TCP test (15s, upload + download + bufferbloat)\n", t.BoldGreen("2)"))
		fmt.Fprintf(w, "    %s  10GbE High-Speed TCP test (10s, 8 streams, large buffers)\n", t.BoldGreen("3)"))
		fmt.Fprintf(w, "    %s  VoIP / Teams UDP Quality test (1 Mbps, 160B packets, jitter & loss)\n", t.BoldGreen("4)"))
		fmt.Fprintf(w, "    %s  Bufferbloat Check (10s download + aggressive latency monitoring)\n", t.BoldGreen("5)"))
		fmt.Fprintf(w, "    %s  Custom (configure every option yourself)\n\n", t.BoldGreen("6)"))

		style := ask("Test style (1-6)", "", "1")

		cfg := protocol.TestConfig{
			Target:         host,
			Port:           port,
			Protocol:       protocol.ProtoTCP,
			Direction:      protocol.DirUpload,
			Streams:        4,
			DurationSec:    10,
			OmitSec:        1,
			IntervalMs:     1000,
			BufferBytes:    128 * 1024,
			MeasureLatency: true,
			Unit:           "auto",
		}

		var cliFlags []string
		switch style {
		case "1":
			_ = ApplyPreset("quick", &cfg)
			cliFlags = append(cliFlags, "--preset quick")
		case "2":
			_ = ApplyPreset("thorough", &cfg)
			cliFlags = append(cliFlags, "--preset thorough")
		case "3":
			_ = ApplyPreset("10g", &cfg)
			cliFlags = append(cliFlags, "--preset 10g")
		case "4":
			_ = ApplyPreset("voip", &cfg)
			cliFlags = append(cliFlags, "--preset voip")
		case "5":
			_ = ApplyPreset("bufferbloat", &cfg)
			cliFlags = append(cliFlags, "--preset bufferbloat")
		default:
			proto := strings.ToLower(ask("Protocol (tcp / udp)", "TCP measures max reliable speed; UDP measures jitter & packet loss at a fixed rate.", "tcp"))
			if proto == "udp" {
				cfg.Protocol = protocol.ProtoUDP
				cliFlags = append(cliFlags, "-u")
				brStr := ask("UDP target bitrate", "Examples: 10M, 50M, 100M, 1G (safe default: 10M).", "10M")
				if br, berr := protocol.ParseBitrate(brStr); berr == nil && br > 0 {
					cfg.BitrateBps = br
				} else {
					cfg.BitrateBps = 10_000_000
				}
				cliFlags = append(cliFlags, "-b "+brStr)
				cfg.OmitSec = 0
			} else {
				cfg.Protocol = protocol.ProtoTCP
				streamsStr := ask("Parallel streams", "More streams help saturate fast or high-latency links (1 = single-app speed, 4 = general, 8 = 10GbE).", "4")
				if s, serr := strconv.Atoi(streamsStr); serr == nil && s > 0 {
					cfg.Streams = s
				}
				cliFlags = append(cliFlags, fmt.Sprintf("-P %d", cfg.Streams))
			}

			dir := strings.ToLower(ask("Direction (upload / download / bidir)", "upload = client->server, download = server->client (-R), bidir = both simultaneously.", "upload"))
			switch dir {
			case "download", "d", "reverse", "r":
				cfg.Direction = protocol.DirDownload
				cliFlags = append(cliFlags, "-R")
			case "bidir", "b", "both":
				cfg.Direction = protocol.DirBidir
				cliFlags = append(cliFlags, "--bidir")
			default:
				cfg.Direction = protocol.DirUpload
			}

			durStr := ask("Duration (seconds)", "10s is standard; 30s exposes throttling or burst limits.", "10")
			if d, derr := strconv.Atoi(durStr); derr == nil && d > 0 {
				cfg.DurationSec = d
			}
			cliFlags = append(cliFlags, fmt.Sprintf("-t %d", cfg.DurationSec))
		}

		mdPath := ask("Save Markdown report to file? (optional, press Enter to skip)", "Example: lan-test.md", "")
		if mdPath != "" {
			cliFlags = append(cliFlags, "--md "+mdPath)
		}

		portPart := ""
		if port != protocol.DefaultPort {
			portPart = fmt.Sprintf(" -p %d", port)
		}
		printEquivalentCommand(w, t, fmt.Sprintf("test %s%s %s", host, portPart, strings.Join(cliFlags, " ")))
		return executeClientTest(ctx, w, t, cfg, "", "", mdPath)
	}
}

func printEquivalentCommand(w io.Writer, t ui.Theme, args string) {
	args = strings.TrimSpace(args)
	fmt.Fprintln(w)
	fmt.Fprintln(w, "  "+t.Rule(72))
	fmt.Fprintf(w, "  %s\n", t.Bold("Equivalent CLI command (save or reuse this next time!):"))
	fmt.Fprintf(w, "    Ubuntu Linux:        %s\n", t.Green("./netpulse "+args))
	fmt.Fprintf(w, "    Windows PowerShell:  %s\n", t.Cyan(".\\netpulse.exe "+args))
	fmt.Fprintln(w, "  "+t.Rule(72))
	fmt.Fprintln(w)
}

// Helper for wizard to read from stdin cleanly
func defaultStdin() io.Reader {
	return os.Stdin
}
