package report

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"netpulse/internal/protocol"
)

// ExportJSON writes the full TestResult as pretty-printed JSON.
func ExportJSON(path string, res *protocol.TestResult) error {
	data, err := json.MarshalIndent(res, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal JSON: %w", err)
	}
	data = append(data, '\n')
	return os.WriteFile(path, data, 0644)
}

// ExportCSV writes per-interval throughput and latency measurements to a CSV file.
func ExportCSV(path string, res *protocol.TestResult) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()

	w := csv.NewWriter(f)
	defer w.Flush()

	header := []string{
		"interval", "start_sec", "end_sec", "omitted",
		"upload_mbps", "upload_bytes",
		"download_mbps", "download_bytes",
		"udp_lost", "udp_total", "udp_jitter_ms",
		"loaded_rtt_ms",
	}
	if err := w.Write(header); err != nil {
		return err
	}
	for _, iv := range res.Intervals {
		row := []string{
			fmt.Sprintf("%d", iv.Index),
			fmt.Sprintf("%.1f", iv.StartSec),
			fmt.Sprintf("%.1f", iv.EndSec),
			fmt.Sprintf("%t", iv.Omitted),
			fmt.Sprintf("%.3f", iv.UploadBps/1e6),
			fmt.Sprintf("%d", iv.UploadBytes),
			fmt.Sprintf("%.3f", iv.DownloadBps/1e6),
			fmt.Sprintf("%d", iv.DownloadBytes),
			fmt.Sprintf("%d", iv.UDPLost),
			fmt.Sprintf("%d", iv.UDPTotal),
			fmt.Sprintf("%.3f", iv.UDPJitterMs),
			fmt.Sprintf("%.3f", iv.LoadedRTTMs),
		}
		if err := w.Write(row); err != nil {
			return err
		}
	}
	return w.Error()
}

// ExportMarkdown writes a clean, ticket/wiki-ready Markdown report.
func ExportMarkdown(path string, res *protocol.TestResult) error {
	var sb strings.Builder
	sb.WriteString("# NetPulse Speed & Bandwidth Test Report\n\n")
	sb.WriteString(fmt.Sprintf("- **Timestamp:** %s\n", res.Timestamp.Format("2006-01-02 15:04:05 MST")))
	sb.WriteString(fmt.Sprintf("- **Mode:** %s (`%s`, `%s`)\n", res.Config.Mode, res.Config.Protocol, res.Config.Direction))
	sb.WriteString(fmt.Sprintf("- **Client:** %s (%s/%s)\n", res.Client.Hostname, res.Client.OS, res.Client.Arch))
	sb.WriteString(fmt.Sprintf("- **Server:** %s (`%s`)\n", res.Server.Hostname, res.Server.Address))
	sb.WriteString(fmt.Sprintf("- **Streams / Duration:** %d stream(s), %ds (omit warmup: %ds)\n", res.Config.Streams, res.Config.DurationSec, res.Config.OmitSec))
	sb.WriteString(fmt.Sprintf("- **Overall Grade:** **%s** — %s\n\n", res.Verdict.OverallGrade, res.Verdict.Headline))

	sb.WriteString("## Throughput Summary\n\n")
	sb.WriteString("| Direction | Average | Peak | Min | Total Transferred | Stability (CV) |\n")
	sb.WriteString("| --- | ---: | ---: | ---: | ---: | ---: |\n")
	if res.Download != nil {
		d := res.Download
		sb.WriteString(fmt.Sprintf("| Download | %s | %s | %s | %s | %.1f%% |\n",
			protocol.FormatBitrate(d.AvgBps, res.Config.Unit),
			protocol.FormatBitrate(d.PeakBps, res.Config.Unit),
			protocol.FormatBitrate(d.MinBps, res.Config.Unit),
			protocol.FormatBytes(d.Bytes),
			d.CVPct))
	}
	if res.Upload != nil {
		u := res.Upload
		sb.WriteString(fmt.Sprintf("| Upload | %s | %s | %s | %s | %.1f%% |\n",
			protocol.FormatBitrate(u.AvgBps, res.Config.Unit),
			protocol.FormatBitrate(u.PeakBps, res.Config.Unit),
			protocol.FormatBitrate(u.MinBps, res.Config.Unit),
			protocol.FormatBytes(u.Bytes),
			u.CVPct))
	}

	if (res.Upload != nil && res.Upload.UDP != nil) || (res.Download != nil && res.Download.UDP != nil) {
		sb.WriteString("\n## UDP Quality\n\n")
		sb.WriteString("| Direction | Packets Sent | Received | Lost | Loss % | Out-of-Order | Jitter |\n")
		sb.WriteString("| --- | ---: | ---: | ---: | ---: | ---: | ---: |\n")
		if res.Upload != nil && res.Upload.UDP != nil {
			u := res.Upload.UDP
			sb.WriteString(fmt.Sprintf("| Upload | %d | %d | %d | %.2f%% | %d | %.2f ms |\n",
				u.PacketsSent, u.PacketsReceived, u.PacketsLost, u.LossPct, u.OutOfOrder, u.JitterMs))
		}
		if res.Download != nil && res.Download.UDP != nil {
			u := res.Download.UDP
			sb.WriteString(fmt.Sprintf("| Download | %d | %d | %d | %.2f%% | %d | %.2f ms |\n",
				u.PacketsSent, u.PacketsReceived, u.PacketsLost, u.LossPct, u.OutOfOrder, u.JitterMs))
		}
	}

	if res.IdleLatency != nil && res.IdleLatency.Samples > 0 {
		sb.WriteString("\n## Latency & Bufferbloat\n\n")
		sb.WriteString("| Phase | Min | Avg | p50 | p95 | Max | Jitter |\n")
		sb.WriteString("| --- | ---: | ---: | ---: | ---: | ---: | ---: |\n")
		il := res.IdleLatency
		sb.WriteString(fmt.Sprintf("| Idle | %.2f ms | %.2f ms | %.2f ms | %.2f ms | %.2f ms | %.2f ms |\n",
			il.MinMs, il.AvgMs, il.P50Ms, il.P95Ms, il.MaxMs, il.JitterMs))
		if res.LoadedLatency != nil && res.LoadedLatency.Samples > 0 {
			ll := res.LoadedLatency
			sb.WriteString(fmt.Sprintf("| Loaded | %.2f ms | %.2f ms | %.2f ms | %.2f ms | %.2f ms | %.2f ms |\n",
				ll.MinMs, ll.AvgMs, ll.P50Ms, ll.P95Ms, ll.MaxMs, ll.JitterMs))
			sb.WriteString(fmt.Sprintf("\n**Bufferbloat Grade:** **%s** (+%.2f ms under load — %s)\n",
				res.Verdict.BufferbloatGrade, res.BufferbloatMs, res.Verdict.BufferbloatDesc))
		}
	}

	sb.WriteString("\n## Analysis & Recommendations\n\n")
	sb.WriteString(fmt.Sprintf("- **Estimated Link Class:** %s\n", res.Verdict.LinkClass))
	if res.Verdict.StabilityRating != "" {
		sb.WriteString(fmt.Sprintf("- **Stability:** %s\n", res.Verdict.StabilityRating))
	}
	if len(res.Verdict.GoodFor) > 0 {
		sb.WriteString(fmt.Sprintf("- **Suitable For:** %s\n", strings.Join(res.Verdict.GoodFor, ", ")))
	}
	if len(res.Verdict.Findings) > 0 {
		sb.WriteString("\n### Key Findings\n\n")
		for _, f := range res.Verdict.Findings {
			sb.WriteString(fmt.Sprintf("- %s\n", f))
		}
	}
	if len(res.Verdict.Tips) > 0 {
		sb.WriteString("\n### Recommendations\n\n")
		for _, tip := range res.Verdict.Tips {
			sb.WriteString(fmt.Sprintf("- %s\n", tip))
		}
	}

	return os.WriteFile(path, []byte(sb.String()), 0644)
}
