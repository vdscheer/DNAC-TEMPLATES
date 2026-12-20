package engine

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"netpulse/internal/protocol"
)

// ServerConfig configures the NetPulse listener server.
type ServerConfig struct {
	BindAddr string
	Port     int
	OneOff   bool
	OnEvent  func(msg string)
}

type serverSession struct {
	id             uint64
	proto          string
	direction      string
	streams        int
	bufferBytes    int
	windowBytes    int
	bitrateBps     int64
	udpPacketBytes int
	startTime      time.Time
	stopCh         chan struct{}
	stopOnce       sync.Once

	// Counters (lock-free atomics for high-speed TCP)
	uploadBytes   uint64
	downloadBytes uint64

	// UDP state
	udpRecv        *UDPTracker
	udpSentPkts    uint64
	udpSentBytes   uint64
	udpClientMu    sync.Mutex
	udpSendStarted bool
	udpWG          sync.WaitGroup
}

func (ss *serverSession) stop() {
	ss.stopOnce.Do(func() {
		close(ss.stopCh)
	})
}

// Server listens on a single TCP+UDP port and serves NetPulse tests.
type Server struct {
	cfg      ServerConfig
	tcpLn    net.Listener
	udpConn  *net.UDPConn
	sessions sync.Map // map[uint64]*serverSession
	wg       sync.WaitGroup
	stopOnce sync.Once
	stopCh   chan struct{}
}

// NewServer creates a new Server with the given configuration.
func NewServer(cfg ServerConfig) *Server {
	if cfg.Port <= 0 {
		cfg.Port = protocol.DefaultPort
	}
	return &Server{
		cfg:    cfg,
		stopCh: make(chan struct{}),
	}
}

func (s *Server) log(format string, args ...interface{}) {
	if s.cfg.OnEvent != nil {
		s.cfg.OnEvent(fmt.Sprintf(format, args...))
	}
}

// ListenAndServe binds both TCP and UDP on the configured port and blocks until ctx is cancelled or OneOff completes.
func (s *Server) ListenAndServe(ctx context.Context) error {
	addr := fmt.Sprintf("%s:%d", s.cfg.BindAddr, s.cfg.Port)

	tcpLn, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("failed to bind TCP %s: %w", addr, err)
	}
	s.tcpLn = tcpLn

	udpAddr, err := net.ResolveUDPAddr("udp", addr)
	if err != nil {
		tcpLn.Close()
		return fmt.Errorf("failed to resolve UDP %s: %w", addr, err)
	}
	udpConn, err := net.ListenUDP("udp", udpAddr)
	if err != nil {
		tcpLn.Close()
		return fmt.Errorf("failed to bind UDP %s: %w", addr, err)
	}
	// Request generous OS socket buffers for high-rate UDP tests
	_ = udpConn.SetReadBuffer(4 * 1024 * 1024)
	_ = udpConn.SetWriteBuffer(4 * 1024 * 1024)
	s.udpConn = udpConn

	s.log("Listening on %s (TCP + UDP)", tcpLn.Addr().String())

	go func() {
		select {
		case <-ctx.Done():
			s.Close()
		case <-s.stopCh:
		}
	}()

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.serveUDP()
	}()

	for {
		conn, err := tcpLn.Accept()
		if err != nil {
			select {
			case <-s.stopCh:
				s.wg.Wait()
				return nil
			case <-ctx.Done():
				s.wg.Wait()
				return nil
			default:
				if errors.Is(err, net.ErrClosed) {
					s.wg.Wait()
					return nil
				}
				continue
			}
		}
		s.wg.Add(1)
		go func(c net.Conn) {
			defer s.wg.Done()
			s.handleTCPConn(c)
		}(conn)
	}
}

// Addr returns the bound TCP address (useful when Port is 0 in tests).
func (s *Server) Addr() net.Addr {
	if s.tcpLn == nil {
		return nil
	}
	return s.tcpLn.Addr()
}

// Close gracefully stops the server.
func (s *Server) Close() {
	s.stopOnce.Do(func() {
		close(s.stopCh)
		if s.tcpLn != nil {
			_ = s.tcpLn.Close()
		}
		if s.udpConn != nil {
			_ = s.udpConn.Close()
		}
		s.sessions.Range(func(_, v interface{}) bool {
			if ss, ok := v.(*serverSession); ok {
				ss.stop()
			}
			return true
		})
	})
}

func (s *Server) handleTCPConn(conn net.Conn) {
	defer conn.Close()

	// Peek first 4 bytes to distinguish Control (JSON) vs Data Stream ("NPT1")
	_ = conn.SetReadDeadline(time.Now().Add(15 * time.Second))
	br := bufio.NewReaderSize(conn, 64*1024)
	peek, err := br.Peek(4)
	if err != nil {
		return
	}
	_ = conn.SetReadDeadline(time.Time{})

	if peek[0] == protocol.MagicTCPData[0] &&
		peek[1] == protocol.MagicTCPData[1] &&
		peek[2] == protocol.MagicTCPData[2] &&
		peek[3] == protocol.MagicTCPData[3] {
		s.handleTCPDataStream(conn, br)
		return
	}

	s.handleControl(conn, br)
}

func (s *Server) handleControl(conn net.Conn, br *bufio.Reader) {
	if tc, ok := conn.(*net.TCPConn); ok {
		_ = tc.SetNoDelay(true) // Instant ping/pong responsiveness on control channel
	}

	remote := conn.RemoteAddr().String()
	enc := json.NewEncoder(conn)
	var writeMu sync.Mutex
	sendMsg := func(m protocol.ControlMessage) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		return enc.Encode(m)
	}

	var activeSession *serverSession
	defer func() {
		if activeSession != nil {
			activeSession.stop()
			s.sessions.Delete(activeSession.id)
		}
	}()

	scanner := bufio.NewScanner(br)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)

	for scanner.Scan() {
		var msg protocol.ControlMessage
		if err := json.Unmarshal(scanner.Bytes(), &msg); err != nil {
			_ = sendMsg(protocol.ControlMessage{Type: "error", Error: "malformed control message"})
			return
		}

		switch msg.Type {
		case "hello":
			host, _ := os.Hostname()
			_ = sendMsg(protocol.ControlMessage{
				Type:     "hello_ack",
				Version:  protocol.Version,
				Hostname: host,
				OS:       runtime.GOOS,
				Arch:     runtime.GOARCH,
			})

		case "ping":
			_ = sendMsg(protocol.ControlMessage{
				Type:       "pong",
				Seq:        msg.Seq,
				ClientTSNs: msg.ClientTSNs,
				ServerTSNs: time.Now().UnixNano(),
			})

		case "start_test":
			if activeSession != nil {
				activeSession.stop()
				s.sessions.Delete(activeSession.id)
			}
			bufSize := msg.BufferBytes
			if bufSize <= 0 {
				bufSize = 128 * 1024
			}
			pktSize := msg.UDPPacketBytes
			if pktSize < protocol.UDPHeaderSize {
				pktSize = 1200
			}
			streams := msg.Streams
			if streams <= 0 {
				streams = 1
			}
			ss := &serverSession{
				id:             msg.TestID,
				proto:          msg.Protocol,
				direction:      msg.Direction,
				streams:        streams,
				bufferBytes:    bufSize,
				windowBytes:    msg.WindowBytes,
				bitrateBps:     msg.BitrateBps,
				udpPacketBytes: pktSize,
				startTime:      time.Now(),
				stopCh:         make(chan struct{}),
				udpRecv:        &UDPTracker{},
			}
			activeSession = ss
			s.sessions.Store(ss.id, ss)
			s.log("Client %s started %s %s test (%d stream(s), %ds)", remote, ss.proto, ss.direction, ss.streams, msg.DurationSec)
			_ = sendMsg(protocol.ControlMessage{
				Type:   "test_ready",
				TestID: ss.id,
			})

		case "stop_test":
			if activeSession == nil {
				_ = sendMsg(protocol.ControlMessage{Type: "test_summary"})
				continue
			}
			ss := activeSession
			// Give in-flight UDP packets a brief grace window to arrive before finalizing counters
			if ss.proto == protocol.ProtoUDP {
				time.Sleep(120 * time.Millisecond)
			}
			ss.stop()
			ss.udpWG.Wait()
			dur := time.Since(ss.startTime).Seconds()
			if dur <= 0 {
				dur = 0.001
			}

			resp := protocol.ControlMessage{
				Type:   "test_summary",
				TestID: ss.id,
			}

			if ss.proto == protocol.ProtoTCP {
				upBytes := atomic.LoadUint64(&ss.uploadBytes)
				downBytes := atomic.LoadUint64(&ss.downloadBytes)
				if upBytes > 0 {
					resp.ServerUpload = &protocol.DirectionSummary{
						Bytes:       upBytes,
						DurationSec: dur,
						AvgBps:      float64(upBytes) * 8.0 / dur,
					}
				}
				if downBytes > 0 {
					resp.ServerDown = &protocol.DirectionSummary{
						Bytes:       downBytes,
						DurationSec: dur,
						AvgBps:      float64(downBytes) * 8.0 / dur,
					}
				}
			} else {
				// UDP: server received = client upload; server sent = client download
				recvBytes, udpSum := ss.udpRecv.Summary(0)
				if udpSum.PacketsReceived > 0 {
					resp.ServerUpload = &protocol.DirectionSummary{
						Bytes:       recvBytes,
						DurationSec: dur,
						AvgBps:      float64(recvBytes) * 8.0 / dur,
						UDP:         udpSum,
					}
				}
				sentPkts := atomic.LoadUint64(&ss.udpSentPkts)
				sentBytes := atomic.LoadUint64(&ss.udpSentBytes)
				if sentPkts > 0 {
					resp.ServerDown = &protocol.DirectionSummary{
						Bytes:       sentBytes,
						DurationSec: dur,
						AvgBps:      float64(sentBytes) * 8.0 / dur,
						UDP: &protocol.UDPSummary{
							PacketsSent: sentPkts,
						},
					}
				}
			}

			s.sessions.Delete(ss.id)
			activeSession = nil
			_ = sendMsg(resp)
			s.log("Client %s finished %s %s test", remote, ss.proto, ss.direction)

			if s.cfg.OneOff {
				go func() {
					time.Sleep(100 * time.Millisecond)
					s.Close()
				}()
			}
		}
	}
}

func (s *Server) handleTCPDataStream(conn net.Conn, br *bufio.Reader) {
	var hdr [protocol.TCPHeaderSize]byte
	if _, err := io.ReadFull(br, hdr[:]); err != nil {
		return
	}
	testID, _, dir, _, ok := protocol.DecodeTCPHeader(hdr[:])
	if !ok {
		return
	}

	val, found := s.sessions.Load(testID)
	if !found {
		return
	}
	ss := val.(*serverSession)

	if tc, ok := conn.(*net.TCPConn); ok {
		if ss.windowBytes > 0 {
			_ = tc.SetReadBuffer(ss.windowBytes)
			_ = tc.SetWriteBuffer(ss.windowBytes)
		}
		_ = tc.SetNoDelay(false)
	}

	buf := make([]byte, ss.bufferBytes)

	if dir == protocol.StreamDirUpload {
		// Drain client upload stream as fast as possible
		for {
			n, err := br.Read(buf)
			if n > 0 {
				atomic.AddUint64(&ss.uploadBytes, uint64(n))
			}
			if err != nil {
				return
			}
		}
	}

	// dir == protocol.StreamDirDownload: send data from server -> client until stopped
	for i := range buf {
		buf[i] = byte(i)
	}
	perStreamRate := int64(0)
	if ss.bitrateBps > 0 && ss.streams > 0 {
		perStreamRate = ss.bitrateBps / int64(ss.streams)
		if perStreamRate <= 0 {
			perStreamRate = 1
		}
	}
	pacer := NewPacer(perStreamRate)

	// Close conn promptly when session stops so blocked Write unblocks
	doneWatch := make(chan struct{})
	go func() {
		select {
		case <-ss.stopCh:
			_ = conn.SetWriteDeadline(time.Now())
		case <-doneWatch:
		}
	}()
	defer close(doneWatch)

	for {
		select {
		case <-ss.stopCh:
			return
		default:
		}
		if !pacer.Wait(len(buf), ss.stopCh) {
			return
		}
		n, err := conn.Write(buf)
		if n > 0 {
			atomic.AddUint64(&ss.downloadBytes, uint64(n))
		}
		if err != nil {
			return
		}
	}
}

func (s *Server) serveUDP() {
	buf := make([]byte, 65536)
	for {
		n, raddr, err := s.udpConn.ReadFromUDP(buf)
		if err != nil {
			select {
			case <-s.stopCh:
				return
			default:
				if errors.Is(err, net.ErrClosed) {
					return
				}
				continue
			}
		}
		recvNs := time.Now().UnixNano()
		if n < 16 {
			continue
		}

		// UDP Data packet?
		if testID, seq, sendNs, ok := protocol.DecodeUDPHeader(buf[:n]); ok {
			if val, found := s.sessions.Load(testID); found {
				ss := val.(*serverSession)
				ss.udpRecv.Record(seq, sendNs, n, recvNs)
			}
			continue
		}

		// UDP Registration packet (for reverse / bidir download)?
		if testID, _, ok := protocol.DecodeUDPReg(buf[:n]); ok {
			if val, found := s.sessions.Load(testID); found {
				ss := val.(*serverSession)
				ss.udpClientMu.Lock()
				if !ss.udpSendStarted && (ss.direction == protocol.DirDownload || ss.direction == protocol.DirBidir) {
					ss.udpSendStarted = true
					ss.udpWG.Add(1)
					target := &net.UDPAddr{IP: append(net.IP(nil), raddr.IP...), Port: raddr.Port, Zone: raddr.Zone}
					go func() {
						defer ss.udpWG.Done()
						s.sendUDPDownload(ss, target)
					}()
				}
				ss.udpClientMu.Unlock()
			}
		}
	}
}

func (s *Server) sendUDPDownload(ss *serverSession, clientAddr *net.UDPAddr) {
	pktSize := ss.udpPacketBytes
	if pktSize < protocol.UDPHeaderSize {
		pktSize = 1200
	}
	buf := make([]byte, pktSize)
	for i := protocol.UDPHeaderSize; i < len(buf); i++ {
		buf[i] = byte(i)
	}
	rate := ss.bitrateBps
	if rate <= 0 {
		rate = 10_000_000 // safe 10 Mbps default for UDP
	}
	pacer := NewPacer(rate)
	var seq uint64

	for {
		select {
		case <-ss.stopCh:
			return
		default:
		}
		if !pacer.Wait(pktSize, ss.stopCh) {
			return
		}
		seq++
		protocol.EncodeUDPHeader(buf, ss.id, seq, time.Now().UnixNano())
		n, err := s.udpConn.WriteToUDP(buf, clientAddr)
		if err != nil {
			return
		}
		atomic.AddUint64(&ss.udpSentPkts, 1)
		atomic.AddUint64(&ss.udpSentBytes, uint64(n))
	}
}
