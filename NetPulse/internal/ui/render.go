package ui

import (
	"fmt"
	"io"
	"math"
	"strings"

	"netpulse/internal/protocol"
)

// RenderBanner prints the NetPulse application header.
func RenderBanner(w io.Writer, t Theme) {
	fmt.Fprintln(w, t.HeavyRule(76))
	if t.Unicode {
		fmt.Fprintf(w, "  %s  %s\n", t.BoldCyan("⚡ NETPULSE "+protocol.Version), t.Dim("Friendly Network Speed, Bandwidth & Bufferbloat Tester"))
	} else {
		fmt.Fprintf(w, "  %s  %s\n", t.BoldCyan("NETPULSE "+protocol.Version), t.Dim("Friendly Network Speed, Bandwidth & Bufferbloat Tester"))
	}
	fmt.Fprintln(w, t.HeavyRule(76))
}

// RenderIntervalHeader prints the live streaming table header.
func RenderIntervalHeader(w io.Writer, t Theme, cfg protocol.TestConfig) {
	fmt.Fprintln(w)
	if cfg.Direction == protocol.DirBidir && cfg.Mode == "client-server" {
		fmt.Fprintf(w, "  %-11s  %-13s  %-13s  %-20s  %-9s\n",
			t.Bold("INTERVAL"), t.Bold("UPLOAD"), t.Bold("DOWNLOAD"), t.Bold("LIVE ACTIVITY"), t.Bold("RTT"))
	} else if cfg.Protocol == protocol.ProtoUDP {
		fmt.Fprintf(w, "  %-11s  %-14s  %-11s  %-20s  %-10s\n",
			t.Bold("INTERVAL"), t.Bold("THROUGHPUT"), t.Bold("TRANSFER"), t.Bold("LIVE BAR"), t.Bold("JITTER/RTT"))
	} else {
		fmt.Fprintf(w, "  %-11s  %-14s  %-11s  %-22s  %-9s\n",
			t.Bold("INTERVAL"), t.Bold("THROUGHPUT"), t.Bold("TRANSFER"), t.Bold("LIVE BAR"), t.Bold("RTT"))
	}
	fmt.Fprintln(w, "  "+t.Rule(72))
}

// RenderIntervalRow prints one live interval row with a dynamic horizontal throughput bar.
func RenderIntervalRow(w io.Writer, t Theme, cfg protocol.TestConfig, iv protocol.IntervalStat, maxSeenBps *float64) {
	timeCol := fmt.Sprintf("%4.1f-%4.1fs", iv.StartSec, iv.EndSec)
	rttCol := "-"
	if iv.LoadedRTTMs > 0 {
		rttCol = fmt.Sprintf("%.1f ms", iv.LoadedRTTMs)
	}
	tag := ""
	if iv.Omitted {
		tag = " " + t.Yellow("[warmup]")
	}

	if cfg.Direction == protocol.DirBidir && cfg.Mode == "client-server" {
		combined := iv.UploadBps + iv.DownloadBps
		if combined > *maxSeenBps {
			*maxSeenBps = combined
		}
		bar := renderBar(combined, *maxSeenBps, 18, t)
		upStr := protocol.FormatBitrate(iv.UploadBps, cfg.Unit)
		dnStr := protocol.FormatBitrate(iv.DownloadBps, cfg.Unit)
		fmt.Fprintf(w, "  %-11s  %-13s  %-13s  %s  %-9s%s\n",
			timeCol, t.Cyan(fmt.Sprintf("%-13s", upStr)), t.Green(fmt.Sprintf("%-13s", dnStr)), bar, rttCol, tag)
		return
	}

	var bps float64
	var bytes uint64
	dirTag := ""
	if iv.DownloadBps > 0 && iv.UploadBps == 0 {
		bps = iv.DownloadBps
		bytes = iv.DownloadBytes
		if cfg.Mode == "internet" {
			dirTag = t.Green("DL ")
		}
	} else {
		bps = iv.UploadBps
		bytes = iv.UploadBytes
		if cfg.Mode == "internet" {
			dirTag = t.Cyan("UL ")
		}
	}

	if bps > *maxSeenBps {
		*maxSeenBps = bps
	}
	bar := renderBar(bps, *maxSeenBps, 20, t)
	rateStr := protocol.FormatBitrate(bps, cfg.Unit)
	xferStr := protocol.FormatBytes(bytes)

	extra := rttCol
	if cfg.Protocol == protocol.ProtoUDP && iv.UDPJitterMs > 0 {
		extra = fmt.Sprintf("%.2fms", iv.UDPJitterMs)
	}

	fmt.Fprintf(w, "  %-11s  %s%-14s  %-11s  %s  %-9s%s\n",
		timeCol, dirTag, t.Bold(fmt.Sprintf("%-14s", rateStr)), xferStr, bar, extra, tag)
}

func renderBar(val, maxVal float64, width int, t Theme) string {
	if maxVal <= 0 {
		maxVal = 1
	}
	ratio := val / maxVal
	if ratio > 1 {
		ratio = 1
	}
	if ratio < 0 {
		ratio = 0
	}
	filled := int(math.Round(ratio * float64(width)))
	if filled > width {
		filled = width
	}
	fillCh := "#"
	emptyCh := "."
	if t.Unicode {
		fillCh = "█"
		emptyCh = "░"
	}
	bar := t.Cyan(strings.Repeat(fillCh, filled)) + t.Dim(strings.Repeat(emptyCh, width-filled))
	return bar
}

// RenderSparkline renders a compact sparkline for a slice of throughput samples.
func RenderSparkline(values []float64, t Theme) string {
	if len(values) == 0 {
		return ""
	}
	blocks := []rune{'_', '.', '-', ':', '=', '+', '*', '#'}
	if t.Unicode {
		blocks = []rune{'▁', '▂', '▃', '▄', '▅', '▆', '▇', '█'}
	}
	minV, maxV := values[0], values[0]
	for _, v := range values {
		if v < minV {
			minV = v
		}
		if v > maxV {
			maxV = v
		}
	}
	span := maxV - minV
	var sb strings.Builder
	for _, v := range values {
		idx := len(blocks) - 1
		if span > 0 {
			idx = int(math.Round(((v - minV) / span) * float64(len(blocks)-1)))
			if idx < 0 {
				idx = 0
			}
			if idx >= len(blocks) {
				idx = len(blocks) - 1
			}
		}
		sb.WriteRune(blocks[idx])
	}
	return t.Cyan(sb.String())
}

// RenderSummary prints the complete post-test dashboard: metrics, chart, latency, and plain-English verdict.
func RenderSummary(w io.Writer, t Theme, res *protocol.TestResult) {
	fmt.Fprintln(w)
	fmt.Fprintln(w, t.HeavyRule(76))
	fmt.Fprintf(w, "  %s\n", t.BoldCyan("TEST SUMMARY & NETWORK HEALTH REPORT"))
	fmt.Fprintln(w, t.HeavyRule(76))

	// 1. Metadata
	fmt.Fprintf(w, "  %-16s %s %s %s\n",
		t.Dim("Path:"),
		t.Bold(res.Client.Hostname),
		t.Arrow(),
		t.Bold(res.Server.Hostname)+" "+t.Dim("("+res.Server.Address+")"))
	modeLabel := strings.ToUpper(res.Config.Protocol)
	if res.Config.Mode == "internet" {
		modeLabel = "Internet HTTPS"
	}
	presetInfo := ""
	if res.Config.Preset != "" {
		presetInfo = fmt.Sprintf("  |  Preset: %s", res.Config.Preset)
	}
	fmt.Fprintf(w, "  %-16s %s  |  Direction: %s  |  Streams: %d  |  Duration: %ds%s\n",
		t.Dim("Configuration:"),
		t.Bold(modeLabel),
		res.Config.Direction,
		res.Config.Streams,
		res.Config.DurationSec,
		presetInfo)

	// 2. Throughput cards
	fmt.Fprintln(w)
	fmt.Fprintf(w, "  %s\n", t.Bold("THROUGHPUT"))
	fmt.Fprintln(w, "  "+t.Rule(72))

	printDir := func(label string, ds *protocol.DirectionSummary, colorFn func(string) string) {
		if ds == nil {
			return
		}
		avg := protocol.FormatBitrate(ds.AvgBps, res.Config.Unit)
		peak := protocol.FormatBitrate(ds.PeakBps, res.Config.Unit)
		minStr := protocol.FormatBitrate(ds.MinBps, res.Config.Unit)
		mbPerSec := ds.AvgBps / 8e6
		fmt.Fprintf(w, "  %-10s %s %s\n",
			t.Bold(label+":"),
			colorFn(fmt.Sprintf("%-14s", avg)),
			t.Dim(fmt.Sprintf("(%.1f MB/s  |  Peak: %s  |  Min: %s  |  Total: %s)",
				mbPerSec, peak, minStr, protocol.FormatBytes(ds.Bytes))))

		if ds.UDP != nil {
			u := ds.UDP
			lossColor := t.Green
			if u.LossPct > 1.0 {
				lossColor = t.Red
			} else if u.LossPct > 0.1 {
				lossColor = t.Yellow
			}
			fmt.Fprintf(w, "  %-10s Sent: %d  |  Recv: %d  |  Lost: %s  |  Out-of-Order: %d  |  Jitter: %.2f ms\n",
				t.Dim("  UDP:"),
				u.PacketsSent,
				u.PacketsReceived,
				lossColor(fmt.Sprintf("%d (%.2f%%)", u.PacketsLost, u.LossPct)),
				u.OutOfOrder,
				u.JitterMs)
		}
	}

	printDir("Download", res.Download, t.BoldGreen)
	printDir("Upload", res.Upload, t.BoldCyan)

	// 3. Throughput sparkline over time
	var upSeries, downSeries []float64
	for _, iv := range res.Intervals {
		if iv.Omitted {
			continue
		}
		if iv.DownloadBps > 0 {
			downSeries = append(downSeries, iv.DownloadBps)
		}
		if iv.UploadBps > 0 {
			upSeries = append(upSeries, iv.UploadBps)
		}
	}
	if len(downSeries) > 1 || len(upSeries) > 1 {
		fmt.Fprintln(w)
		fmt.Fprintf(w, "  %s\n", t.Bold("THROUGHPUT OVER TIME"))
		fmt.Fprintln(w, "  "+t.Rule(72))
		if len(downSeries) > 1 {
			fmt.Fprintf(w, "  %-10s %s   %s\n",
				t.Green("Download:"),
				RenderSparkline(downSeries, t),
				t.Dim(fmt.Sprintf("(min %s -> peak %s)",
					protocol.FormatBitrate(res.Download.MinBps, res.Config.Unit),
					protocol.FormatBitrate(res.Download.PeakBps, res.Config.Unit))))
		}
		if len(upSeries) > 1 {
			fmt.Fprintf(w, "  %-10s %s   %s\n",
				t.Cyan("Upload:"),
				RenderSparkline(upSeries, t),
				t.Dim(fmt.Sprintf("(min %s -> peak %s)",
					protocol.FormatBitrate(res.Upload.MinBps, res.Config.Unit),
					protocol.FormatBitrate(res.Upload.PeakBps, res.Config.Unit))))
		}
	}

	// 4. Latency & Bufferbloat
	if res.IdleLatency != nil && res.IdleLatency.Samples > 0 {
		fmt.Fprintln(w)
		fmt.Fprintf(w, "  %s\n", t.Bold("LATENCY & BUFFERBLOAT"))
		fmt.Fprintln(w, "  "+t.Rule(72))
		il := res.IdleLatency
		fmt.Fprintf(w, "  %-16s Avg: %-8s  Min: %-8s  p95: %-8s  Max: %-8s  Jitter: %.2f ms\n",
			t.Dim("Idle RTT:"),
			t.Bold(fmt.Sprintf("%.2f ms", il.AvgMs)),
			fmt.Sprintf("%.2f ms", il.MinMs),
			fmt.Sprintf("%.2f ms", il.P95Ms),
			fmt.Sprintf("%.2f ms", il.MaxMs),
			il.JitterMs)

		if res.LoadedLatency != nil && res.LoadedLatency.Samples > 0 {
			ll := res.LoadedLatency
			fmt.Fprintf(w, "  %-16s Avg: %-8s  Min: %-8s  p95: %-8s  Max: %-8s  Jitter: %.2f ms\n",
				t.Dim("Loaded RTT:"),
				t.Bold(fmt.Sprintf("%.2f ms", ll.AvgMs)),
				fmt.Sprintf("%.2f ms", ll.MinMs),
				fmt.Sprintf("%.2f ms", ll.P95Ms),
				fmt.Sprintf("%.2f ms", ll.MaxMs),
				ll.JitterMs)
			if res.Verdict.BufferbloatGrade != "" {
				fmt.Fprintf(w, "  %-16s %s  +%.2f ms under load — %s\n",
					t.Dim("Bufferbloat:"),
					t.GradeColor(res.Verdict.BufferbloatGrade),
					res.BufferbloatMs,
					res.Verdict.BufferbloatDesc)
			}
		}
	}

	// 5. Plain-English Verdict
	v := res.Verdict
	fmt.Fprintln(w)
	fmt.Fprintf(w, "  %s  %s  %s\n", t.Bold("VERDICT"), t.GradeColor(v.OverallGrade), t.Bold(v.Headline))
	fmt.Fprintln(w, "  "+t.Rule(72))
	fmt.Fprintf(w, "  %-16s %s\n", t.Dim("Estimated Link:"), v.LinkClass)
	if v.StabilityRating != "" {
		fmt.Fprintf(w, "  %-16s %s\n", t.Dim("Stability:"), v.StabilityRating)
	}
	if len(v.GoodFor) > 0 {
		fmt.Fprintf(w, "  %-16s %s\n", t.Dim("Suitable For:"), strings.Join(v.GoodFor, "  |  "))
	}
	if len(v.Findings) > 0 {
		fmt.Fprintln(w)
		fmt.Fprintf(w, "  %s\n", t.Bold("What this means:"))
		for _, f := range v.Findings {
			fmt.Fprintf(w, "    %s %s\n", t.Cyan(t.Bullet()), f)
		}
	}
	if len(v.Tips) > 0 {
		fmt.Fprintln(w)
		fmt.Fprintf(w, "  %s\n", t.Bold("Tips & Next Steps:"))
		for _, tip := range v.Tips {
			fmt.Fprintf(w, "    %s %s\n", t.Yellow(t.Arrow()), tip)
		}
	}

	fmt.Fprintln(w)
	fmt.Fprintln(w, t.HeavyRule(76))
}
