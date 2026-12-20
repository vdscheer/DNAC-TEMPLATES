package engine

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"netpulse/internal/analysis"
	"netpulse/internal/protocol"
)

// ClientCallbacks lets the UI display real-time progress without coupling engine to terminal I/O.
type ClientCallbacks struct {
	OnPhase    func(phase string)
	OnServer   func(info protocol.EndpointInfo)
	OnIdlePing func(done, total int, rttMs float64)
	OnInterval func(stat protocol.IntervalStat)
}

type ctrlConn struct {
	conn    net.Conn
	enc     *json.Encoder
	scanner *bufio.Scanner
	mu      sync.Mutex
}

func newCtrlConn(c net.Conn) *ctrlConn {
	if tc, ok := c.(*net.TCPConn); ok {
		_ = tc.SetNoDelay(true)
	}
	sc := bufio.NewScanner(c)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	return &ctrlConn{
		conn:    c,
		enc:     json.NewEncoder(c),
		scanner: sc,
	}
}

func (cc *ctrlConn) RoundTrip(msg protocol.ControlMessage, timeout time.Duration) (protocol.ControlMessage, error) {
	cc.mu.Lock()
	defer cc.mu.Unlock()

	if timeout > 0 {
		_ = cc.conn.SetDeadline(time.Now().Add(timeout))
		defer func() { _ = cc.conn.SetDeadline(time.Time{}) }()
	}
	if err := cc.enc.Encode(msg); err != nil {
		return protocol.ControlMessage{}, err
	}
	if !cc.scanner.Scan() {
		if err := cc.scanner.Err(); err != nil {
			return protocol.ControlMessage{}, err
		}
		return protocol.ControlMessage{}, errors.New("server closed control connection unexpectedly")
	}
	var resp protocol.ControlMessage
	if err := json.Unmarshal(cc.scanner.Bytes(), &resp); err != nil {
		return protocol.ControlMessage{}, fmt.Errorf("invalid server response: %w", err)
	}
	if resp.Type == "error" {
		return resp, errors.New(resp.Error)
	}
	return resp, nil
}

func (cc *ctrlConn) Close() {
	_ = cc.conn.Close()
}

func randomTestID() uint64 {
	var b [8]byte
	if _, err := rand.Read(b[:]); err == nil {
		id := binary.BigEndian.Uint64(b[:])
		if id != 0 {
			return id
		}
	}
	return uint64(time.Now().UnixNano())
}

// RunClientTest executes a full client/server bandwidth and latency test.
func RunClientTest(ctx context.Context, cfg protocol.TestConfig, cb ClientCallbacks) (*protocol.TestResult, error) {
	// Apply sensible defaults
	if cfg.Port <= 0 {
		cfg.Port = protocol.DefaultPort
	}
	if cfg.Protocol == "" {
		cfg.Protocol = protocol.ProtoTCP
	}
	if cfg.Direction == "" {
		cfg.Direction = protocol.DirUpload
	}
	if cfg.Streams <= 0 {
		cfg.Streams = 4
	}
	if cfg.DurationSec <= 0 {
		cfg.DurationSec = 10
	}
	if cfg.IntervalMs <= 0 {
		cfg.IntervalMs = 1000
	}
	if cfg.BufferBytes <= 0 {
		cfg.BufferBytes = 128 * 1024
	}
	if cfg.Protocol == protocol.ProtoUDP {
		if cfg.UDPPacketBytes < protocol.UDPHeaderSize {
			cfg.UDPPacketBytes = 1200
		}
		if cfg.BitrateBps <= 0 {
			cfg.BitrateBps = 10_000_000 // 10 Mbps safe default for UDP
		}
	}
	if cfg.Unit == "" {
		cfg.Unit = "auto"
	}
	cfg.Mode = "client-server"

	addr := net.JoinHostPort(cfg.Target, fmt.Sprintf("%d", cfg.Port))
	if cb.OnPhase != nil {
		cb.OnPhase(fmt.Sprintf("Connecting to NetPulse server at %s...", addr))
	}

	dialer := &net.Dialer{Timeout: 8 * time.Second}
	rawConn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, explainDialError(cfg.Target, cfg.Port, err)
	}
	ctrl := newCtrlConn(rawConn)
	defer ctrl.Close()

	// 1. Handshake
	localHost, _ := os.Hostname()
	clientInfo := protocol.EndpointInfo{
		Hostname: localHost,
		OS:       runtime.GOOS,
		Arch:     runtime.GOARCH,
		Address:  rawConn.LocalAddr().String(),
		Version:  protocol.Version,
	}

	helloResp, err := ctrl.RoundTrip(protocol.ControlMessage{
		Type:     "hello",
		Version:  protocol.Version,
		Hostname: localHost,
		OS:       runtime.GOOS,
		Arch:     runtime.GOARCH,
	}, 5*time.Second)
	if err != nil {
		return nil, fmt.Errorf("handshake with %s failed: %w", addr, err)
	}
	serverInfo := protocol.EndpointInfo{
		Hostname: helloResp.Hostname,
		OS:       helloResp.OS,
		Arch:     helloResp.Arch,
		Address:  rawConn.RemoteAddr().String(),
		Version:  helloResp.Version,
	}
	if cb.OnServer != nil {
		cb.OnServer(serverInfo)
	}

	result := &protocol.TestResult{
		TestID:    randomTestID(),
		Timestamp: time.Now(),
		Config:    cfg,
		Client:    clientInfo,
		Server:    serverInfo,
	}

	// 2. Idle latency baseline
	if cfg.MeasureLatency {
		if cb.OnPhase != nil {
			cb.OnPhase("Measuring idle latency baseline (15 probes)...")
		}
		idleSamples := make([]float64, 0, 15)
		sent := 0
		for i := 1; i <= 15; i++ {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			default:
			}
			sent++
			t0 := time.Now()
			_, err := ctrl.RoundTrip(protocol.ControlMessage{
				Type:       "ping",
				Seq:        uint64(i),
				ClientTSNs: t0.UnixNano(),
			}, 3*time.Second)
			if err == nil {
				rttMs := float64(time.Since(t0).Nanoseconds()) / 1e6
				idleSamples = append(idleSamples, rttMs)
				if cb.OnIdlePing != nil {
					cb.OnIdlePing(i, 15, rttMs)
				}
			}
			time.Sleep(25 * time.Millisecond)
		}
		result.IdleLatency = SummarizeLatencies(idleSamples, sent)
	}

	// 3. Negotiate start_test
	if cb.OnPhase != nil {
		cb.OnPhase(fmt.Sprintf("Starting %s %s test (%d stream(s), %ds + %ds warmup)...",
			strings.ToUpper(cfg.Protocol), cfg.Direction, cfg.Streams, cfg.DurationSec, cfg.OmitSec))
	}

	_, err = ctrl.RoundTrip(protocol.ControlMessage{
		Type:           "start_test",
		TestID:         result.TestID,
		Protocol:       cfg.Protocol,
		Direction:      cfg.Direction,
		Streams:        cfg.Streams,
		DurationSec:    cfg.DurationSec,
		OmitSec:        cfg.OmitSec,
		BufferBytes:    cfg.BufferBytes,
		WindowBytes:    cfg.WindowBytes,
		BitrateBps:     cfg.BitrateBps,
		UDPPacketBytes: cfg.UDPPacketBytes,
	}, 5*time.Second)
	if err != nil {
		return nil, fmt.Errorf("server rejected test start: %w", err)
	}

	// 4. Launch traffic workers + loaded latency probe + interval reporter
	stopData := make(chan struct{})
	var stopOnce sync.Once
	stopWorkers := func() {
		stopOnce.Do(func() { close(stopData) })
	}

	var upBytes uint64
	var downBytes uint64
	var udpClientSentPkts uint64
	var udpClientRecv *UDPTracker

	var workerWG sync.WaitGroup
	var streamErrMu sync.Mutex
	var firstStreamErr error
	recordErr := func(e error) {
		if e == nil {
			return
		}
		streamErrMu.Lock()
		if firstStreamErr == nil {
			firstStreamErr = e
		}
		streamErrMu.Unlock()
	}

	wantUp := cfg.Direction == protocol.DirUpload || cfg.Direction == protocol.DirBidir
	wantDown := cfg.Direction == protocol.DirDownload || cfg.Direction == protocol.DirBidir

	if cfg.Protocol == protocol.ProtoTCP {
		perStreamRate := int64(0)
		if cfg.BitrateBps > 0 && cfg.Streams > 0 {
			perStreamRate = cfg.BitrateBps / int64(cfg.Streams)
			if perStreamRate <= 0 {
				perStreamRate = 1
			}
		}

		if wantUp {
			for i := 0; i < cfg.Streams; i++ {
				workerWG.Add(1)
				go func(streamID uint16) {
					defer workerWG.Done()
					if err := runTCPUploadStream(ctx, addr, result.TestID, streamID, cfg, perStreamRate, &upBytes, stopData); err != nil {
						recordErr(err)
					}
				}(uint16(i + 1))
			}
		}
		if wantDown {
			for i := 0; i < cfg.Streams; i++ {
				workerWG.Add(1)
				go func(streamID uint16) {
					defer workerWG.Done()
					if err := runTCPDownloadStream(ctx, addr, result.TestID, streamID, cfg, &downBytes, stopData); err != nil {
						recordErr(err)
					}
				}(uint16(i + 1))
			}
		}
	} else {
		// UDP
		udpAddr, err := net.ResolveUDPAddr("udp", addr)
		if err != nil {
			stopWorkers()
			return nil, fmt.Errorf("cannot resolve UDP address %s: %w", addr, err)
		}
		udpConn, err := net.DialUDP("udp", nil, udpAddr)
		if err != nil {
			stopWorkers()
			return nil, fmt.Errorf("failed to open UDP socket to %s: %w", addr, err)
		}
		_ = udpConn.SetReadBuffer(4 * 1024 * 1024)
		_ = udpConn.SetWriteBuffer(4 * 1024 * 1024)
		defer udpConn.Close()

		if wantDown {
			udpClientRecv = &UDPTracker{}
			// Send registration packets so server learns our UDP source address/port
			reg := protocol.EncodeUDPReg(result.TestID, 1)
			for k := 0; k < 5; k++ {
				_, _ = udpConn.Write(reg[:])
				time.Sleep(10 * time.Millisecond)
			}
			workerWG.Add(1)
			go func() {
				defer workerWG.Done()
				buf := make([]byte, 65536)
				for {
					select {
					case <-stopData:
						return
					default:
					}
					_ = udpConn.SetReadDeadline(time.Now().Add(150 * time.Millisecond))
					n, err := udpConn.Read(buf)
					if err != nil {
						if ne, ok := err.(net.Error); ok && ne.Timeout() {
							continue
						}
						return
					}
					recvNs := time.Now().UnixNano()
					if tid, seq, sendNs, ok := protocol.DecodeUDPHeader(buf[:n]); ok && tid == result.TestID {
						udpClientRecv.Record(seq, sendNs, n, recvNs)
						atomic.AddUint64(&downBytes, uint64(n))
					}
				}
			}()
		}

		if wantUp {
			workerWG.Add(1)
			go func() {
				defer workerWG.Done()
				buf := make([]byte, cfg.UDPPacketBytes)
				for i := protocol.UDPHeaderSize; i < len(buf); i++ {
					buf[i] = byte(i)
				}
				pacer := NewPacer(cfg.BitrateBps)
				var seq uint64
				for {
					select {
					case <-stopData:
						return
					default:
					}
					if !pacer.Wait(cfg.UDPPacketBytes, stopData) {
						return
					}
					seq++
					protocol.EncodeUDPHeader(buf, result.TestID, seq, time.Now().UnixNano())
					n, err := udpConn.Write(buf)
					if err != nil {
						return
					}
					atomic.AddUint64(&udpClientSentPkts, 1)
					atomic.AddUint64(&upBytes, uint64(n))
				}
			}()
		}
	}

	// Loaded latency probe goroutine (measures bufferbloat while data flows)
	var loadedMu sync.Mutex
	var loadedSamples []float64
	var loadedSent int
	var intervalRttSum float64
	var intervalRttCnt int

	var probeWG sync.WaitGroup
	if cfg.MeasureLatency {
		probeWG.Add(1)
		go func() {
			defer probeWG.Done()
			ticker := time.NewTicker(120 * time.Millisecond)
			defer ticker.Stop()
			var seq uint64 = 1000
			for {
				select {
				case <-stopData:
					return
				case <-ctx.Done():
					return
				case <-ticker.C:
					seq++
					t0 := time.Now()
					_, err := ctrl.RoundTrip(protocol.ControlMessage{
						Type:       "ping",
						Seq:        seq,
						ClientTSNs: t0.UnixNano(),
					}, 2*time.Second)
					loadedMu.Lock()
					loadedSent++
					if err == nil {
						rtt := float64(time.Since(t0).Nanoseconds()) / 1e6
						loadedSamples = append(loadedSamples, rtt)
						intervalRttSum += rtt
						intervalRttCnt++
					}
					loadedMu.Unlock()
				}
			}
		}()
	}

	// Interval sampling loop
	totalSec := cfg.OmitSec + cfg.DurationSec
	intervalDur := time.Duration(cfg.IntervalMs) * time.Millisecond
	startTime := time.Now()
	endTime := startTime.Add(time.Duration(totalSec) * time.Second)
	omitEnd := startTime.Add(time.Duration(cfg.OmitSec) * time.Second)

	var lastUp uint64
	var lastDown uint64
	var measuredStartUp uint64
	var measuredStartDown uint64
	measuredStarted := cfg.OmitSec == 0
	measuredStartTime := startTime

	ticker := time.NewTicker(intervalDur)
	defer ticker.Stop()
	lastTick := startTime
	idx := 0

loop:
	for {
		select {
		case <-ctx.Done():
			stopWorkers()
			workerWG.Wait()
			probeWG.Wait()
			return nil, ctx.Err()
		case now := <-ticker.C:
			if now.After(endTime) {
				now = endTime
			}
			dt := now.Sub(lastTick).Seconds()
			if dt <= 0 {
				dt = 0.001
			}
			curUp := atomic.LoadUint64(&upBytes)
			curDown := atomic.LoadUint64(&downBytes)
			dUp := curUp - lastUp
			dDown := curDown - lastDown
			lastUp = curUp
			lastDown = curDown

			startSec := lastTick.Sub(startTime).Seconds()
			endSec := now.Sub(startTime).Seconds()
			omitted := cfg.OmitSec > 0 && endSec <= float64(cfg.OmitSec)+0.05

			if !measuredStarted && !now.Before(omitEnd) {
				measuredStarted = true
				measuredStartUp = curUp
				measuredStartDown = curDown
				measuredStartTime = now
			}

			var rttAvg float64
			loadedMu.Lock()
			if intervalRttCnt > 0 {
				rttAvg = intervalRttSum / float64(intervalRttCnt)
				intervalRttSum = 0
				intervalRttCnt = 0
			}
			loadedMu.Unlock()

			idx++
			iv := protocol.IntervalStat{
				Index:         idx,
				StartSec:      math.Round(startSec*10) / 10,
				EndSec:        math.Round(endSec*10) / 10,
				Omitted:       omitted,
				UploadBytes:   dUp,
				UploadBps:     float64(dUp) * 8.0 / dt,
				DownloadBytes: dDown,
				DownloadBps:   float64(dDown) * 8.0 / dt,
				LoadedRTTMs:   rttAvg,
			}
			if udpClientRecv != nil {
				_, recv, lost, jit := udpClientRecv.IntervalDelta()
				iv.UDPTotal = recv + lost
				iv.UDPLost = lost
				iv.UDPJitterMs = jit
			}

			result.Intervals = append(result.Intervals, iv)
			if cb.OnInterval != nil {
				cb.OnInterval(iv)
			}

			lastTick = now
			if !now.Before(endTime) || time.Since(startTime) >= time.Duration(totalSec)*time.Second {
				break loop
			}
		}
	}

	// 5. Stop workers and collect server summary
	measuredDur := time.Since(measuredStartTime).Seconds()
	stopWorkers()
	workerWG.Wait()
	probeWG.Wait()

	if firstStreamErr != nil && atomic.LoadUint64(&upBytes) == 0 && atomic.LoadUint64(&downBytes) == 0 {
		return nil, fmt.Errorf("data stream failed: %w", firstStreamErr)
	}

	summaryResp, err := ctrl.RoundTrip(protocol.ControlMessage{
		Type:   "stop_test",
		TestID: result.TestID,
	}, 5*time.Second)
	if err != nil {
		// Non-fatal if we already have client metrics, continue gracefully
		summaryResp = protocol.ControlMessage{}
	}

	if measuredDur <= 0 {
		measuredDur = float64(cfg.DurationSec)
	}

	finalUpBytes := atomic.LoadUint64(&upBytes) - measuredStartUp
	finalDownBytes := atomic.LoadUint64(&downBytes) - measuredStartDown

	if wantUp {
		var udpSum *protocol.UDPSummary
		if cfg.Protocol == protocol.ProtoUDP {
			sentPkts := atomic.LoadUint64(&udpClientSentPkts)
			if summaryResp.ServerUpload != nil && summaryResp.ServerUpload.UDP != nil {
				u := *summaryResp.ServerUpload.UDP
				if sentPkts > u.PacketsReceived {
					u.PacketsSent = sentPkts
					u.PacketsLost = sentPkts - u.PacketsReceived
					u.LossPct = float64(u.PacketsLost) / float64(sentPkts) * 100.0
				}
				udpSum = &u
				// For UDP upload, use server-received bytes for accurate goodput if no omit was used
				if cfg.OmitSec == 0 && summaryResp.ServerUpload.Bytes > 0 {
					finalUpBytes = summaryResp.ServerUpload.Bytes
				}
			} else {
				udpSum = &protocol.UDPSummary{PacketsSent: sentPkts}
			}
		}
		result.Upload = SummarizeIntervals(result.Intervals, true, finalUpBytes, measuredDur, udpSum)
	}

	if wantDown {
		var udpSum *protocol.UDPSummary
		if cfg.Protocol == protocol.ProtoUDP && udpClientRecv != nil {
			var serverSent uint64
			if summaryResp.ServerDown != nil && summaryResp.ServerDown.UDP != nil {
				serverSent = summaryResp.ServerDown.UDP.PacketsSent
			}
			_, udpSum = udpClientRecv.Summary(serverSent)
		}
		result.Download = SummarizeIntervals(result.Intervals, false, finalDownBytes, measuredDur, udpSum)
	}

	if cfg.MeasureLatency && loadedSent > 0 {
		result.LoadedLatency = SummarizeLatencies(loadedSamples, loadedSent)
	}

	result.Verdict = analysis.Evaluate(result)
	return result, nil
}

func runTCPUploadStream(ctx context.Context, addr string, testID uint64, streamID uint16, cfg protocol.TestConfig, perStreamRate int64, counter *uint64, stop <-chan struct{}) error {
	dialer := &net.Dialer{Timeout: 6 * time.Second}
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return err
	}
	defer conn.Close()

	if tc, ok := conn.(*net.TCPConn); ok {
		if cfg.WindowBytes > 0 {
			_ = tc.SetWriteBuffer(cfg.WindowBytes)
			_ = tc.SetReadBuffer(cfg.WindowBytes)
		}
		_ = tc.SetNoDelay(false)
	}

	hdr := protocol.EncodeTCPHeader(testID, streamID, protocol.StreamDirUpload, 0)
	if _, err := conn.Write(hdr[:]); err != nil {
		return err
	}

	buf := make([]byte, cfg.BufferBytes)
	for i := range buf {
		buf[i] = byte(i)
	}

	doneWatch := make(chan struct{})
	go func() {
		select {
		case <-stop:
			_ = conn.SetWriteDeadline(time.Now())
		case <-doneWatch:
		}
	}()
	defer close(doneWatch)

	pacer := NewPacer(perStreamRate)
	for {
		select {
		case <-stop:
			return nil
		default:
		}
		if !pacer.Wait(len(buf), stop) {
			return nil
		}
		n, err := conn.Write(buf)
		if n > 0 {
			atomic.AddUint64(counter, uint64(n))
		}
		if err != nil {
			select {
			case <-stop:
				return nil
			default:
				return err
			}
		}
	}
}

func runTCPDownloadStream(ctx context.Context, addr string, testID uint64, streamID uint16, cfg protocol.TestConfig, counter *uint64, stop <-chan struct{}) error {
	dialer := &net.Dialer{Timeout: 6 * time.Second}
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return err
	}
	defer conn.Close()

	if tc, ok := conn.(*net.TCPConn); ok {
		if cfg.WindowBytes > 0 {
			_ = tc.SetReadBuffer(cfg.WindowBytes)
			_ = tc.SetWriteBuffer(cfg.WindowBytes)
		}
		_ = tc.SetNoDelay(false)
	}

	hdr := protocol.EncodeTCPHeader(testID, streamID, protocol.StreamDirDownload, 0)
	if _, err := conn.Write(hdr[:]); err != nil {
		return err
	}

	doneWatch := make(chan struct{})
	go func() {
		select {
		case <-stop:
			_ = conn.SetReadDeadline(time.Now())
		case <-doneWatch:
		}
	}()
	defer close(doneWatch)

	buf := make([]byte, cfg.BufferBytes)
	for {
		select {
		case <-stop:
			return nil
		default:
		}
		n, err := conn.Read(buf)
		if n > 0 {
			atomic.AddUint64(counter, uint64(n))
		}
		if err != nil {
			select {
			case <-stop:
				return nil
			default:
				return nil
			}
		}
	}
}

func explainDialError(host string, port int, err error) error {
	msg := err.Error()
	var hint string
	switch {
	case strings.Contains(msg, "connection refused"):
		hint = fmt.Sprintf(
			"Nothing is listening on %s:%d.\n"+
				"  -> Start the server on the target host:  netpulse server -p %d\n"+
				"  -> Verify you are using the same port on both ends.", host, port, port)
	case strings.Contains(msg, "timeout") || strings.Contains(msg, "timed out"):
		hint = fmt.Sprintf(
			"Timed out reaching %s:%d (likely blocked by a firewall or unreachable subnet).\n"+
				"  -> Ubuntu firewall:      sudo ufw allow %d/tcp && sudo ufw allow %d/udp\n"+
				"  -> Windows PowerShell:   New-NetFirewallRule -DisplayName 'NetPulse' -Direction Inbound -Protocol TCP -LocalPort %d -Action Allow",
			host, port, port, port, port)
	case strings.Contains(msg, "no such host"):
		hint = fmt.Sprintf(
			"DNS could not resolve %q.\n"+
				"  -> Double-check the spelling or test directly with an IP address (e.g., 10.0.0.5).", host)
	default:
		hint = "Verify routing, DNS, and that 'netpulse server' is running on the target machine."
	}
	return fmt.Errorf("could not connect to %s:%d: %v\n\nTroubleshooting hint:\n%s", host, port, err, hint)
}
