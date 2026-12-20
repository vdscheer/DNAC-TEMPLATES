package analysis

import (
	"fmt"
	"math"

	"netpulse/internal/protocol"
)

// Evaluate builds a human-readable Verdict with plain-English diagnosis,
// bufferbloat grade, link class estimate, and actionable tips.
func Evaluate(res *protocol.TestResult) protocol.Verdict {
	v := protocol.Verdict{
		OverallGrade: "A",
	}

	primary := res.Download
	if primary == nil {
		primary = res.Upload
	}
	if res.Download != nil && res.Upload != nil {
		if res.Upload.AvgBps > res.Download.AvgBps {
			primary = res.Upload
		}
	}

	var avgBps float64
	if primary != nil {
		avgBps = primary.AvgBps
	}

	v.LinkClass = classifyLink(avgBps, res.Config.Mode)
	v.GoodFor = classifyUseCases(avgBps, res)

	// Stability rating from coefficient of variation (CV%)
	if primary != nil {
		cv := primary.CVPct
		switch {
		case cv < 5:
			v.StabilityRating = fmt.Sprintf("Rock-solid (%.1f%% variation)", cv)
		case cv < 12:
			v.StabilityRating = fmt.Sprintf("Stable (%.1f%% variation)", cv)
		case cv < 25:
			v.StabilityRating = fmt.Sprintf("Moderate fluctuations (%.1f%% variation)", cv)
			v.Findings = append(v.Findings, fmt.Sprintf("Throughput fluctuated by %.1f%% across intervals — could indicate shared link contention or Wi-Fi interference.", cv))
		default:
			v.StabilityRating = fmt.Sprintf("Unstable / bursty (%.1f%% variation)", cv)
			v.Findings = append(v.Findings, fmt.Sprintf("High throughput variance (%.1f%%) — check for competing traffic, rate policing, or wireless interference.", cv))
			v.Tips = append(v.Tips, "Re-run with a longer duration (-t 30) to separate short bursts from sustained link capacity.")
		}
	}

	// Score starts at 100 and deducts for quality issues
	score := 100

	// Bufferbloat grading (if both idle and loaded latency were measured)
	if res.IdleLatency != nil && res.IdleLatency.Samples > 0 && res.LoadedLatency != nil && res.LoadedLatency.Samples > 0 {
		delta := res.LoadedLatency.AvgMs - res.IdleLatency.AvgMs
		if delta < 0 {
			delta = 0
		}
		res.BufferbloatMs = math.Round(delta*100) / 100
		grade, desc, penalty := gradeBufferbloat(delta)
		v.BufferbloatGrade = grade
		v.BufferbloatDesc = desc
		score -= penalty

		if delta > 30 {
			v.Findings = append(v.Findings, fmt.Sprintf("Bufferbloat detected: latency jumped by +%.1f ms under load (%.1f ms idle -> %.1f ms loaded).", delta, res.IdleLatency.AvgMs, res.LoadedLatency.AvgMs))
			v.Tips = append(v.Tips, "Enable Smart Queue Management (SQM / fq_codel / CAKE) or QoS shaping on your router/firewall to keep video calls and SSH responsive under load.")
		} else if delta <= 5 {
			v.Findings = append(v.Findings, fmt.Sprintf("Excellent latency under load: only +%.1f ms increase while saturated.", delta))
		}
	}

	// UDP packet loss & jitter analysis
	checkUDP := func(label string, ds *protocol.DirectionSummary) {
		if ds == nil || ds.UDP == nil {
			return
		}
		u := ds.UDP
		if u.LossPct > 5.0 {
			score -= 35
			v.Findings = append(v.Findings, fmt.Sprintf("Severe %s UDP packet loss (%.2f%%, %d/%d lost) — target bitrate likely exceeds link or NIC capacity.", label, u.LossPct, u.PacketsLost, u.PacketsSent))
			v.Tips = append(v.Tips, "Lower the target bitrate (-b) to find the highest loss-free rate, or check switch port errors / duplex / QoS drops.")
		} else if u.LossPct > 1.0 {
			score -= 20
			v.Findings = append(v.Findings, fmt.Sprintf("Noticeable %s UDP packet loss (%.2f%%) — real-time voice/video will experience glitches.", label, u.LossPct))
			v.Tips = append(v.Tips, "Inspect interface error counters (CRC/drops) and verify UDP socket buffers (-w 4M).")
		} else if u.LossPct > 0.1 {
			score -= 8
			v.Findings = append(v.Findings, fmt.Sprintf("Minor %s UDP packet loss (%.2f%%) — acceptable for bulk traffic, borderline for strict VoIP.", label, u.LossPct))
		} else {
			v.Findings = append(v.Findings, fmt.Sprintf("Clean %s UDP delivery: %.2f%% loss across %d packets.", label, u.LossPct, u.PacketsSent))
		}

		if u.JitterMs > 30 {
			score -= 20
			v.Findings = append(v.Findings, fmt.Sprintf("High %s UDP jitter (%.2f ms) — expect choppy voice/video calls (target < 15 ms).", label, u.JitterMs))
		} else if u.JitterMs > 10 {
			score -= 8
			v.Findings = append(v.Findings, fmt.Sprintf("Moderate %s UDP jitter (%.2f ms) — noticeable on sensitive VoIP links.", label, u.JitterMs))
		}
	}
	checkUDP("upload", res.Upload)
	checkUDP("download", res.Download)

	// TCP tuning hints
	if res.Config.Protocol == protocol.ProtoTCP && res.Config.Mode == "client-server" {
		if res.Config.Streams == 1 && res.IdleLatency != nil && res.IdleLatency.AvgMs > 15 && avgBps < 500e6 {
			v.Tips = append(v.Tips, "You used 1 TCP stream over a >15 ms link. Try parallel streams (-P 4 or -P 8) to overcome TCP Bandwidth-Delay Product limits.")
		}
		if avgBps > 85e6 && avgBps < 98e6 {
			v.Findings = append(v.Findings, "Throughput sits right near ~94 Mbps — classic signature of a 100 Mbps Fast Ethernet link (check cabling or NIC negotiation if you expected 1 Gbps).")
		} else if avgBps > 880e6 && avgBps < 960e6 {
			v.Findings = append(v.Findings, "Throughput sits near ~940 Mbps — saturating a standard 1 Gbps Ethernet link (wire-rate after TCP/IP headers).")
		}
		if res.Upload != nil && res.Download != nil && res.Upload.AvgBps > 0 && res.Download.AvgBps > 0 {
			ratio := res.Download.AvgBps / res.Upload.AvgBps
			if ratio > 3.0 || ratio < 0.33 {
				v.Findings = append(v.Findings, fmt.Sprintf("Asymmetric throughput detected (Download %s vs Upload %s) — common on WAN/ISP circuits or asymmetric QoS policies.",
					protocol.FormatBitrate(res.Download.AvgBps, res.Config.Unit),
					protocol.FormatBitrate(res.Upload.AvgBps, res.Config.Unit)))
			}
		}
	}

	// Idle latency hints
	if res.IdleLatency != nil && res.IdleLatency.Samples > 0 {
		if res.IdleLatency.AvgMs < 2 {
			v.Findings = append(v.Findings, fmt.Sprintf("Sub-2 ms idle latency (%.2f ms) — local LAN / data-center hop.", res.IdleLatency.AvgMs))
		} else if res.IdleLatency.AvgMs > 150 {
			score -= 10
			v.Findings = append(v.Findings, fmt.Sprintf("High baseline latency (%.1f ms) — long-haul WAN, satellite, or congested transit path.", res.IdleLatency.AvgMs))
		}
	}

	if primary != nil && primary.CVPct >= 25 {
		score -= 15
	} else if primary != nil && primary.CVPct >= 12 {
		score -= 5
	}

	// Map score -> overall grade & headline
	switch {
	case score >= 95:
		v.OverallGrade = "A+"
		v.Headline = "Outstanding link performance — fast, consistent, and responsive."
	case score >= 85:
		v.OverallGrade = "A"
		v.Headline = "Healthy connection — strong throughput and clean latency."
	case score >= 75:
		v.OverallGrade = "B"
		v.Headline = "Good connection with minor overhead or variability under load."
	case score >= 60:
		v.OverallGrade = "C"
		v.Headline = "Usable connection, but latency inflation, jitter, or instability needs attention."
	case score >= 45:
		v.OverallGrade = "D"
		v.Headline = "Degraded link — noticeable loss, jitter, or bufferbloat impacting real-time apps."
	default:
		v.OverallGrade = "F"
		v.Headline = "Poor link quality — significant packet loss or severe congestion detected."
	}

	if len(v.Tips) == 0 {
		v.Tips = append(v.Tips, "Run 'netpulse explain <topic>' (e.g. bufferbloat, streams, udp) to dig deeper into these metrics.")
	}

	return v
}

func gradeBufferbloat(deltaMs float64) (grade string, desc string, penalty int) {
	switch {
	case deltaMs < 5:
		return "A+", "Zero noticeable latency increase under load", 0
	case deltaMs < 15:
		return "A", "Minimal latency increase — great for video calls & SSH", 0
	case deltaMs < 30:
		return "B", "Slight latency rise under full load — generally smooth", 5
	case deltaMs < 60:
		return "C", "Moderate bufferbloat — voice/video calls may feel sluggish during large transfers", 15
	case deltaMs < 150:
		return "D", "Heavy bufferbloat — interactive apps lag noticeably under load", 25
	default:
		return "F", "Severe bufferbloat — queuing delays severely disrupt real-time traffic", 35
	}
}

func classifyLink(bps float64, mode string) string {
	switch {
	case bps >= 8e9:
		return "10 Gbps+ High-Speed Link (10GbE / Localhost / NVMe-class)"
	case bps >= 2.1e9:
		return "2.5–5 Gbps Multi-Gig Ethernet / Fast Backbone"
	case bps >= 800e6:
		return "1 Gbps Gigabit Ethernet / Fiber"
	case bps >= 300e6:
		return "Wi-Fi 6 / High-Speed Broadband / Shared 1G"
	case bps >= 85e6:
		return "100 Mbps Fast Ethernet / Standard Broadband"
	case bps >= 25e6:
		return "Wi-Fi / Branch WAN / Mid-Tier Broadband"
	case bps >= 5e6:
		return "Low-Bandwidth WAN / Remote VPN / Cellular"
	case bps > 0:
		if mode == "internet" {
			return "Constrained WAN / Satellite / Congested Link"
		}
		return "Constrained or Rate-Limited Link"
	default:
		return "No Throughput Recorded"
	}
}

func classifyUseCases(bps float64, res *protocol.TestResult) []string {
	var good []string
	mbps := bps / 1e6
	highLoss := false
	if res.Upload != nil && res.Upload.UDP != nil && res.Upload.UDP.LossPct > 2 {
		highLoss = true
	}
	if res.Download != nil && res.Download.UDP != nil && res.Download.UDP.LossPct > 2 {
		highLoss = true
	}
	severeBloat := res.BufferbloatMs > 100

	if mbps >= 1 && !highLoss && !severeBloat {
		good = append(good, "SSH / Remote Admin")
	}
	if mbps >= 5 && !highLoss && !severeBloat {
		good = append(good, "Teams / Zoom / VoIP Calls")
	}
	if mbps >= 25 && !highLoss {
		good = append(good, "4K Video Streaming")
	}
	if mbps >= 100 {
		good = append(good, "Fast File Transfers / Git / Docker")
	}
	if mbps >= 800 {
		good = append(good, "VM Migrations / Backups / SAN-class Bulk")
	}
	if len(good) == 0 {
		good = append(good, "Basic Web / Text Traffic (investigate link issues)")
	}
	return good
}
