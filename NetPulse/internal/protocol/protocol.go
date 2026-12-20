package protocol

import (
	"encoding/binary"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

const (
	Version     = "1.0.0"
	DefaultPort = 5209

	ProtoTCP = "tcp"
	ProtoUDP = "udp"

	DirUpload   = "upload"
	DirDownload = "download"
	DirBidir    = "bidir"

	StreamDirUpload   byte = 1 // client -> server
	StreamDirDownload byte = 2 // server -> client

	TCPHeaderSize = 16
	UDPHeaderSize = 28
	UDPRegSize    = 16
)

var (
	MagicTCPData = [4]byte{'N', 'P', 'T', '1'}
	MagicUDPData = [4]byte{'N', 'P', 'U', '1'}
	MagicUDPReg  = [4]byte{'N', 'P', 'R', '1'}
)

// ControlMessage is exchanged as newline-delimited JSON over the control TCP connection.
type ControlMessage struct {
	Type string `json:"type"`

	// Hello fields
	Version  string `json:"version,omitempty"`
	Hostname string `json:"hostname,omitempty"`
	OS       string `json:"os,omitempty"`
	Arch     string `json:"arch,omitempty"`

	// Ping / Pong fields
	Seq        uint64 `json:"seq,omitempty"`
	ClientTSNs int64  `json:"client_ts_ns,omitempty"`
	ServerTSNs int64  `json:"server_ts_ns,omitempty"`

	// StartTest / TestReady fields
	TestID         uint64 `json:"test_id,omitempty"`
	Protocol       string `json:"protocol,omitempty"`
	Direction      string `json:"direction,omitempty"`
	Streams        int    `json:"streams,omitempty"`
	DurationSec    int    `json:"duration_sec,omitempty"`
	OmitSec        int    `json:"omit_sec,omitempty"`
	BufferBytes    int    `json:"buffer_bytes,omitempty"`
	WindowBytes    int    `json:"window_bytes,omitempty"`
	BitrateBps     int64  `json:"bitrate_bps,omitempty"`
	UDPPacketBytes int    `json:"udp_packet_bytes,omitempty"`

	// Summary / Error fields
	Error        string            `json:"error,omitempty"`
	ServerUpload *DirectionSummary `json:"server_upload,omitempty"`
	ServerDown   *DirectionSummary `json:"server_download,omitempty"`
}

// EndpointInfo describes a client or server machine.
type EndpointInfo struct {
	Hostname string `json:"hostname"`
	OS       string `json:"os"`
	Arch     string `json:"arch"`
	Address  string `json:"address,omitempty"`
	Version  string `json:"version"`
}

// TestConfig captures the effective parameters used for a test run.
type TestConfig struct {
	Mode           string `json:"mode"` // "client-server" or "internet"
	Target         string `json:"target"`
	Port           int    `json:"port,omitempty"`
	Protocol       string `json:"protocol"`
	Direction      string `json:"direction"`
	Streams        int    `json:"streams"`
	DurationSec    int    `json:"duration_sec"`
	OmitSec        int    `json:"omit_sec"`
	IntervalMs     int    `json:"interval_ms"`
	BufferBytes    int    `json:"buffer_bytes"`
	WindowBytes    int    `json:"window_bytes,omitempty"`
	BitrateBps     int64  `json:"bitrate_bps,omitempty"`
	UDPPacketBytes int    `json:"udp_packet_bytes,omitempty"`
	MeasureLatency bool   `json:"measure_latency"`
	Preset         string `json:"preset,omitempty"`
	Unit           string `json:"unit"`
}

// IntervalStat is a single reporting slice (e.g., 1 second) of throughput and quality.
type IntervalStat struct {
	Index         int     `json:"index"`
	StartSec      float64 `json:"start_sec"`
	EndSec        float64 `json:"end_sec"`
	Omitted       bool    `json:"omitted"`
	UploadBytes   uint64  `json:"upload_bytes,omitempty"`
	UploadBps     float64 `json:"upload_bps,omitempty"`
	DownloadBytes uint64  `json:"download_bytes,omitempty"`
	DownloadBps   float64 `json:"download_bps,omitempty"`
	UDPLost       uint64  `json:"udp_lost,omitempty"`
	UDPTotal      uint64  `json:"udp_total,omitempty"`
	UDPJitterMs   float64 `json:"udp_jitter_ms,omitempty"`
	LoadedRTTMs   float64 `json:"loaded_rtt_ms,omitempty"`
}

// LatencySummary summarizes a set of RTT probe measurements.
type LatencySummary struct {
	Samples  int     `json:"samples"`
	Sent     int     `json:"sent"`
	Lost     int     `json:"lost"`
	LossPct  float64 `json:"loss_pct"`
	MinMs    float64 `json:"min_ms"`
	AvgMs    float64 `json:"avg_ms"`
	P50Ms    float64 `json:"p50_ms"`
	P95Ms    float64 `json:"p95_ms"`
	P99Ms    float64 `json:"p99_ms"`
	MaxMs    float64 `json:"max_ms"`
	JitterMs float64 `json:"jitter_ms"`
}

// UDPSummary holds packet-level quality metrics for UDP runs.
type UDPSummary struct {
	PacketsSent     uint64  `json:"packets_sent"`
	PacketsReceived uint64  `json:"packets_received"`
	PacketsLost     uint64  `json:"packets_lost"`
	OutOfOrder      uint64  `json:"out_of_order"`
	LossPct         float64 `json:"loss_pct"`
	JitterMs        float64 `json:"jitter_ms"`
}

// DirectionSummary holds aggregate metrics for one transfer direction (upload or download).
type DirectionSummary struct {
	Bytes       uint64      `json:"bytes"`
	DurationSec float64     `json:"duration_sec"`
	AvgBps      float64     `json:"avg_bps"`
	PeakBps     float64     `json:"peak_bps"`
	MinBps      float64     `json:"min_bps"`
	MedianBps   float64     `json:"median_bps"`
	StdDevBps   float64     `json:"stddev_bps"`
	CVPct       float64     `json:"cv_pct"` // Coefficient of variation (%)
	UDP         *UDPSummary `json:"udp,omitempty"`
}

// Verdict provides a plain-English diagnosis of the test results.
type Verdict struct {
	OverallGrade     string   `json:"overall_grade"`
	Headline         string   `json:"headline"`
	LinkClass        string   `json:"link_class"`
	StabilityRating  string   `json:"stability_rating"`
	BufferbloatGrade string   `json:"bufferbloat_grade,omitempty"`
	BufferbloatDesc  string   `json:"bufferbloat_description,omitempty"`
	GoodFor          []string `json:"good_for,omitempty"`
	Findings         []string `json:"findings,omitempty"`
	Tips             []string `json:"tips,omitempty"`
}

// TestResult is the complete, exportable record of a NetPulse run.
type TestResult struct {
	TestID         uint64            `json:"test_id"`
	Timestamp      time.Time         `json:"timestamp"`
	Config         TestConfig        `json:"config"`
	Client         EndpointInfo      `json:"client"`
	Server         EndpointInfo      `json:"server"`
	Upload         *DirectionSummary `json:"upload,omitempty"`
	Download       *DirectionSummary `json:"download,omitempty"`
	IdleLatency    *LatencySummary   `json:"idle_latency,omitempty"`
	LoadedLatency  *LatencySummary   `json:"loaded_latency,omitempty"`
	BufferbloatMs  float64           `json:"bufferbloat_ms,omitempty"`
	Intervals      []IntervalStat    `json:"intervals"`
	Verdict        Verdict           `json:"verdict"`
	InternetServer string            `json:"internet_server,omitempty"`
}

// EncodeTCPHeader builds the 16-byte header sent at the start of every TCP data stream.
func EncodeTCPHeader(testID uint64, streamID uint16, dir byte, flags byte) [TCPHeaderSize]byte {
	var hdr [TCPHeaderSize]byte
	copy(hdr[0:4], MagicTCPData[:])
	binary.BigEndian.PutUint64(hdr[4:12], testID)
	binary.BigEndian.PutUint16(hdr[12:14], streamID)
	hdr[14] = dir
	hdr[15] = flags
	return hdr
}

// DecodeTCPHeader parses a 16-byte TCP data stream header.
func DecodeTCPHeader(hdr []byte) (testID uint64, streamID uint16, dir byte, flags byte, ok bool) {
	if len(hdr) < TCPHeaderSize {
		return 0, 0, 0, 0, false
	}
	if hdr[0] != MagicTCPData[0] || hdr[1] != MagicTCPData[1] || hdr[2] != MagicTCPData[2] || hdr[3] != MagicTCPData[3] {
		return 0, 0, 0, 0, false
	}
	testID = binary.BigEndian.Uint64(hdr[4:12])
	streamID = binary.BigEndian.Uint16(hdr[12:14])
	dir = hdr[14]
	flags = hdr[15]
	return testID, streamID, dir, flags, true
}

// EncodeUDPHeader writes the 28-byte UDP test packet header into buf.
func EncodeUDPHeader(buf []byte, testID uint64, seq uint64, sendTimeNs int64) {
	copy(buf[0:4], MagicUDPData[:])
	binary.BigEndian.PutUint64(buf[4:12], testID)
	binary.BigEndian.PutUint64(buf[12:20], seq)
	binary.BigEndian.PutUint64(buf[20:28], uint64(sendTimeNs))
}

// DecodeUDPHeader parses a 28-byte UDP test packet header.
func DecodeUDPHeader(buf []byte) (testID uint64, seq uint64, sendTimeNs int64, ok bool) {
	if len(buf) < UDPHeaderSize {
		return 0, 0, 0, false
	}
	if buf[0] != MagicUDPData[0] || buf[1] != MagicUDPData[1] || buf[2] != MagicUDPData[2] || buf[3] != MagicUDPData[3] {
		return 0, 0, 0, false
	}
	testID = binary.BigEndian.Uint64(buf[4:12])
	seq = binary.BigEndian.Uint64(buf[12:20])
	sendTimeNs = int64(binary.BigEndian.Uint64(buf[20:28]))
	return testID, seq, sendTimeNs, true
}

// EncodeUDPReg builds a 16-byte UDP registration packet for reverse/bidir UDP NAT punch-through.
func EncodeUDPReg(testID uint64, streamID uint16) [UDPRegSize]byte {
	var pkt [UDPRegSize]byte
	copy(pkt[0:4], MagicUDPReg[:])
	binary.BigEndian.PutUint64(pkt[4:12], testID)
	binary.BigEndian.PutUint16(pkt[12:14], streamID)
	return pkt
}

// DecodeUDPReg parses a 16-byte UDP registration packet.
func DecodeUDPReg(buf []byte) (testID uint64, streamID uint16, ok bool) {
	if len(buf) < UDPRegSize {
		return 0, 0, false
	}
	if buf[0] != MagicUDPReg[0] || buf[1] != MagicUDPReg[1] || buf[2] != MagicUDPReg[2] || buf[3] != MagicUDPReg[3] {
		return 0, 0, false
	}
	return binary.BigEndian.Uint64(buf[4:12]), binary.BigEndian.Uint16(buf[12:14]), true
}

// ParseBitrate parses human-friendly bitrates like "100M", "1.5G", "500K", "50Mbps", "0".
// Returns bits per second.
func ParseBitrate(raw string) (int64, error) {
	s := strings.TrimSpace(raw)
	if s == "" || s == "0" || strings.EqualFold(s, "unlimited") || strings.EqualFold(s, "max") {
		return 0, nil
	}
	upper := strings.ToUpper(s)
	// Strip optional trailing "BPS" or "/S"
	upper = strings.TrimSuffix(upper, "/S")
	upper = strings.TrimSuffix(upper, "BPS")
	upper = strings.TrimSpace(upper)

	mult := 1.0
	switch {
	case strings.HasSuffix(upper, "G"):
		mult = 1e9
		upper = strings.TrimSuffix(upper, "G")
	case strings.HasSuffix(upper, "M"):
		mult = 1e6
		upper = strings.TrimSuffix(upper, "M")
	case strings.HasSuffix(upper, "K"):
		mult = 1e3
		upper = strings.TrimSuffix(upper, "K")
	}

	val, err := strconv.ParseFloat(strings.TrimSpace(upper), 64)
	if err != nil || val < 0 || math.IsNaN(val) || math.IsInf(val, 0) {
		return 0, fmt.Errorf("invalid bitrate %q (examples: 10M, 100Mbps, 1.5G, 500K, or 0 for unlimited)", raw)
	}
	return int64(val * mult), nil
}

// ParseBytes parses byte sizes like "128K", "4M", "1200", "64KB".
func ParseBytes(raw string) (int, error) {
	s := strings.TrimSpace(raw)
	if s == "" || s == "0" {
		return 0, nil
	}
	upper := strings.ToUpper(s)
	upper = strings.TrimSuffix(upper, "B")
	upper = strings.TrimSpace(upper)

	mult := 1.0
	switch {
	case strings.HasSuffix(upper, "G"):
		mult = 1024 * 1024 * 1024
		upper = strings.TrimSuffix(upper, "G")
	case strings.HasSuffix(upper, "M"):
		mult = 1024 * 1024
		upper = strings.TrimSuffix(upper, "M")
	case strings.HasSuffix(upper, "K"):
		mult = 1024
		upper = strings.TrimSuffix(upper, "K")
	}

	val, err := strconv.ParseFloat(strings.TrimSpace(upper), 64)
	if err != nil || val < 0 || math.IsNaN(val) || math.IsInf(val, 0) {
		return 0, fmt.Errorf("invalid byte size %q (examples: 1200, 64K, 128KB, 4M)", raw)
	}
	return int(val * mult), nil
}

// FormatBitrate formats bits per second using the requested unit ("auto", "Mbps", "Gbps", "Kbps", "MB/s").
func FormatBitrate(bps float64, unit string) string {
	switch strings.ToLower(strings.TrimSpace(unit)) {
	case "gbps", "g":
		return fmt.Sprintf("%.2f Gbps", bps/1e9)
	case "mbps", "m":
		return fmt.Sprintf("%.2f Mbps", bps/1e6)
	case "kbps", "k":
		return fmt.Sprintf("%.1f Kbps", bps/1e3)
	case "mb/s", "mbytes", "mb":
		return fmt.Sprintf("%.2f MB/s", bps/8e6)
	case "gb/s", "gbytes":
		return fmt.Sprintf("%.3f GB/s", bps/8e9)
	default: // auto
		switch {
		case bps >= 1e9:
			return fmt.Sprintf("%.2f Gbps", bps/1e9)
		case bps >= 1e6:
			return fmt.Sprintf("%.2f Mbps", bps/1e6)
		case bps >= 1e3:
			return fmt.Sprintf("%.1f Kbps", bps/1e3)
		default:
			return fmt.Sprintf("%.0f bps", bps)
		}
	}
}

// FormatBytes formats a byte count into human-friendly units.
func FormatBytes(b uint64) string {
	const (
		KB = 1024.0
		MB = KB * 1024
		GB = MB * 1024
		TB = GB * 1024
	)
	f := float64(b)
	switch {
	case f >= TB:
		return fmt.Sprintf("%.2f TB", f/TB)
	case f >= GB:
		return fmt.Sprintf("%.2f GB", f/GB)
	case f >= MB:
		return fmt.Sprintf("%.2f MB", f/MB)
	case f >= KB:
		return fmt.Sprintf("%.1f KB", f/KB)
	default:
		return fmt.Sprintf("%d B", b)
	}
}
