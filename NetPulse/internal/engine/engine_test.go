package engine

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"netpulse/internal/analysis"
	"netpulse/internal/protocol"
	"netpulse/internal/report"
)

func startTestServer(t *testing.T) (int, func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())

	// Pick a free ephemeral port cleanly
	probeLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen probe failed: %v", err)
	}
	port := probeLn.Addr().(*net.TCPAddr).Port
	probeLn.Close()

	srv := NewServer(ServerConfig{
		BindAddr: "127.0.0.1",
		Port:     port,
	})
	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.ListenAndServe(ctx)
	}()

	// Wait for TCP listener to be ready
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if srv.Addr() != nil {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if srv.Addr() == nil {
		cancel()
		t.Fatalf("server failed to bind port %d", port)
	}

	cleanup := func() {
		cancel()
		srv.Close()
		<-errCh
	}
	return port, cleanup
}

func TestParsersAndFormatters(t *testing.T) {
	cases := []struct {
		in   string
		want int64
	}{
		{"0", 0},
		{"unlimited", 0},
		{"10M", 10_000_000},
		{"100Mbps", 100_000_000},
		{"1.5G", 1_500_000_000},
		{"500K", 500_000},
	}
	for _, tc := range cases {
		got, err := protocol.ParseBitrate(tc.in)
		if err != nil || got != tc.want {
			t.Errorf("ParseBitrate(%q) = (%d, %v), want (%d, nil)", tc.in, got, err, tc.want)
		}
	}

	if _, err := protocol.ParseBitrate("bogus"); err == nil {
		t.Errorf("expected error for invalid bitrate")
	}

	b, err := protocol.ParseBytes("256K")
	if err != nil || b != 256*1024 {
		t.Errorf("ParseBytes(256K) = (%d, %v), want %d", b, err, 256*1024)
	}

	if got := protocol.FormatBitrate(940e6, "auto"); !strings.Contains(got, "940.00 Mbps") {
		t.Errorf("FormatBitrate(940e6, auto) = %q", got)
	}
	if got := protocol.FormatBitrate(800e6, "MB/s"); !strings.Contains(got, "100.00 MB/s") {
		t.Errorf("FormatBitrate(800e6, MB/s) = %q", got)
	}
}

func TestTCPDirectionsAndLatency(t *testing.T) {
	port, cleanup := startTestServer(t)
	defer cleanup()

	directions := []string{protocol.DirUpload, protocol.DirDownload, protocol.DirBidir}
	for _, dir := range directions {
		t.Run("TCP_"+dir, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()

			cfg := protocol.TestConfig{
				Target:         "127.0.0.1",
				Port:           port,
				Protocol:       protocol.ProtoTCP,
				Direction:      dir,
				Streams:        2,
				DurationSec:    2,
				OmitSec:        0,
				IntervalMs:     500,
				BufferBytes:    64 * 1024,
				MeasureLatency: true,
				Unit:           "auto",
			}
			res, err := RunClientTest(ctx, cfg, ClientCallbacks{})
			if err != nil {
				t.Fatalf("TCP %s failed: %v", dir, err)
			}
			if dir == protocol.DirUpload || dir == protocol.DirBidir {
				if res.Upload == nil || res.Upload.Bytes == 0 || res.Upload.AvgBps <= 0 {
					t.Fatalf("TCP %s expected non-zero upload, got %+v", dir, res.Upload)
				}
			}
			if dir == protocol.DirDownload || dir == protocol.DirBidir {
				if res.Download == nil || res.Download.Bytes == 0 || res.Download.AvgBps <= 0 {
					t.Fatalf("TCP %s expected non-zero download, got %+v", dir, res.Download)
				}
			}
			if res.IdleLatency == nil || res.IdleLatency.Samples == 0 {
				t.Fatalf("expected idle latency samples")
			}
			if res.LoadedLatency == nil || res.LoadedLatency.Samples == 0 {
				t.Fatalf("expected loaded latency samples")
			}
			if res.Verdict.OverallGrade == "" || res.Verdict.BufferbloatGrade == "" {
				t.Fatalf("expected verdict and bufferbloat grade, got %+v", res.Verdict)
			}
		})
	}
}

func TestUDPUploadAndReverse(t *testing.T) {
	port, cleanup := startTestServer(t)
	defer cleanup()

	for _, dir := range []string{protocol.DirUpload, protocol.DirDownload} {
		t.Run("UDP_"+dir, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()

			cfg := protocol.TestConfig{
				Target:         "127.0.0.1",
				Port:           port,
				Protocol:       protocol.ProtoUDP,
				Direction:      dir,
				Streams:        1,
				DurationSec:    2,
				OmitSec:        0,
				IntervalMs:     500,
				BitrateBps:     15_000_000, // 15 Mbps
				UDPPacketBytes: 1200,
				MeasureLatency: true,
			}
			res, err := RunClientTest(ctx, cfg, ClientCallbacks{})
			if err != nil {
				t.Fatalf("UDP %s failed: %v", dir, err)
			}
			if dir == protocol.DirUpload {
				if res.Upload == nil || res.Upload.UDP == nil || res.Upload.UDP.PacketsReceived == 0 {
					t.Fatalf("UDP upload missing server-side UDP stats: %+v", res.Upload)
				}
			} else {
				if res.Download == nil || res.Download.UDP == nil || res.Download.UDP.PacketsReceived == 0 {
					t.Fatalf("UDP download missing client-side UDP stats: %+v", res.Download)
				}
			}
		})
	}
}

func TestInternetModeWithLocalHTTPServer(t *testing.T) {
	payload := make([]byte, 512*1024)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			w.WriteHeader(http.StatusOK)
			return
		}
		if r.URL.Path == "/ping" {
			w.WriteHeader(http.StatusOK)
			return
		}
		_, _ = w.Write(payload)
	}))
	defer ts.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	res, err := RunInternetTest(ctx, InternetConfig{
		DownloadURL:    ts.URL + "/down",
		UploadURL:      ts.URL + "/up",
		PingURL:        ts.URL + "/ping",
		Streams:        2,
		DurationSec:    2,
		MeasureLatency: true,
		Unit:           "Mbps",
	}, ClientCallbacks{})
	if err != nil {
		t.Fatalf("RunInternetTest failed: %v", err)
	}
	if res.Download == nil || res.Download.Bytes == 0 {
		t.Fatalf("expected download bytes > 0")
	}
	if res.Upload == nil || res.Upload.Bytes == 0 {
		t.Fatalf("expected upload bytes > 0")
	}
	if res.IdleLatency == nil || res.IdleLatency.Samples == 0 {
		t.Fatalf("expected idle latency samples")
	}
}

func TestReportExportsAndVerdict(t *testing.T) {
	res := &protocol.TestResult{
		TestID:    42,
		Timestamp: time.Now(),
		Config: protocol.TestConfig{
			Mode:        "client-server",
			Protocol:    protocol.ProtoUDP,
			Direction:   protocol.DirUpload,
			Streams:     1,
			DurationSec: 10,
			Unit:        "auto",
		},
		Client: protocol.EndpointInfo{Hostname: "client-box", OS: "linux", Arch: "amd64"},
		Server: protocol.EndpointInfo{Hostname: "server-box", Address: "10.0.0.5:5209"},
		Upload: &protocol.DirectionSummary{
			Bytes:   12_500_000,
			AvgBps:  10_000_000,
			PeakBps: 11_000_000,
			MinBps:  9_500_000,
			CVPct:   3.2,
			UDP: &protocol.UDPSummary{
				PacketsSent:     1000,
				PacketsReceived: 920,
				PacketsLost:     80,
				LossPct:         8.0,
				JitterMs:        35.0,
			},
		},
		IdleLatency:   &protocol.LatencySummary{Samples: 10, AvgMs: 5.0, MinMs: 4.5, P95Ms: 6.0, MaxMs: 6.2},
		LoadedLatency: &protocol.LatencySummary{Samples: 20, AvgMs: 85.0, MinMs: 20.0, P95Ms: 120.0, MaxMs: 140.0},
		Intervals: []protocol.IntervalStat{
			{Index: 1, StartSec: 0, EndSec: 1, UploadBps: 10_000_000, UploadBytes: 1_250_000, LoadedRTTMs: 85.0},
		},
	}

	res.Verdict = analysis.Evaluate(res)
	if res.Verdict.BufferbloatGrade != "D" {
		t.Errorf("expected bufferbloat grade D for +80ms delta, got %q", res.Verdict.BufferbloatGrade)
	}
	if res.Verdict.OverallGrade != "F" {
		t.Errorf("expected severe degradation grade F for 8%% loss + 35ms jitter + 80ms bloat, got %q", res.Verdict.OverallGrade)
	}

	dir := t.TempDir()
	jsonPath := filepath.Join(dir, "out.json")
	csvPath := filepath.Join(dir, "out.csv")
	mdPath := filepath.Join(dir, "out.md")

	if err := report.ExportJSON(jsonPath, res); err != nil {
		t.Fatalf("ExportJSON failed: %v", err)
	}
	if err := report.ExportCSV(csvPath, res); err != nil {
		t.Fatalf("ExportCSV failed: %v", err)
	}
	if err := report.ExportMarkdown(mdPath, res); err != nil {
		t.Fatalf("ExportMarkdown failed: %v", err)
	}

	rawJSON, err := os.ReadFile(jsonPath)
	if err != nil {
		t.Fatal(err)
	}
	var decoded protocol.TestResult
	if err := json.Unmarshal(rawJSON, &decoded); err != nil {
		t.Fatalf("exported JSON invalid: %v", err)
	}
	rawMD, err := os.ReadFile(mdPath)
	if err != nil || !strings.Contains(string(rawMD), "# NetPulse Speed & Bandwidth Test Report") {
		t.Fatalf("unexpected markdown output")
	}
}
