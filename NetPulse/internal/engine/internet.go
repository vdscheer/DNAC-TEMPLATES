package engine

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"netpulse/internal/analysis"
	"netpulse/internal/protocol"
)

const (
	DefaultInternetDownURL = "https://speed.cloudflare.com/__down?bytes=25000000"
	DefaultInternetUpURL   = "https://speed.cloudflare.com/__up"
	DefaultInternetPingURL = "https://speed.cloudflare.com/__down?bytes=0"
)

// InternetConfig configures a standalone HTTP/HTTPS Internet speed test.
type InternetConfig struct {
	DownloadURL    string
	UploadURL      string
	PingURL        string
	Streams        int
	DurationSec    int
	DownloadOnly   bool
	MeasureLatency bool
	Unit           string
	InsecureTLS    bool
}

// patternReader streams synthetic bytes from memory up to a limit or until ctx is cancelled.
type patternReader struct {
	ctx   context.Context
	chunk []byte
	rem   int64
}

func (p *patternReader) Read(dst []byte) (int, error) {
	select {
	case <-p.ctx.Done():
		return 0, io.EOF
	default:
	}
	if p.rem <= 0 {
		return 0, io.EOF
	}
	n := len(dst)
	if int64(n) > p.rem {
		n = int(p.rem)
	}
	copied := 0
	for copied < n {
		c := copy(dst[copied:n], p.chunk)
		copied += c
	}
	p.rem -= int64(n)
	return n, nil
}

// RunInternetTest runs a standalone HTTP/HTTPS speed test with zero remote server setup.
func RunInternetTest(ctx context.Context, cfg InternetConfig, cb ClientCallbacks) (*protocol.TestResult, error) {
	if cfg.DownloadURL == "" {
		cfg.DownloadURL = DefaultInternetDownURL
	}
	if cfg.UploadURL == "" {
		cfg.UploadURL = DefaultInternetUpURL
	}
	if cfg.PingURL == "" {
		cfg.PingURL = DefaultInternetPingURL
	}
	if cfg.Streams <= 0 {
		cfg.Streams = 4
	}
	if cfg.DurationSec <= 0 {
		cfg.DurationSec = 8
	}
	if cfg.Unit == "" {
		cfg.Unit = "auto"
	}

	transport := &http.Transport{
		Proxy:               http.ProxyFromEnvironment,
		MaxIdleConns:        cfg.Streams * 4,
		MaxIdleConnsPerHost: cfg.Streams * 4,
		TLSClientConfig:     &tls.Config{InsecureSkipVerify: cfg.InsecureTLS},
	}
	httpClient := &http.Client{
		Transport: transport,
		Timeout:   30 * time.Second,
	}
	defer transport.CloseIdleConnections()

	localHost, _ := os.Hostname()
	dir := protocol.DirBidir
	if cfg.DownloadOnly {
		dir = protocol.DirDownload
	}

	res := &protocol.TestResult{
		TestID:    randomTestID(),
		Timestamp: time.Now(),
		Config: protocol.TestConfig{
			Mode:           "internet",
			Target:         cfg.DownloadURL,
			Protocol:       "https",
			Direction:      dir,
			Streams:        cfg.Streams,
			DurationSec:    cfg.DurationSec,
			IntervalMs:     1000,
			MeasureLatency: cfg.MeasureLatency,
			Unit:           cfg.Unit,
		},
		Client: protocol.EndpointInfo{
			Hostname: localHost,
			OS:       runtime.GOOS,
			Arch:     runtime.GOARCH,
			Version:  protocol.Version,
		},
		Server: protocol.EndpointInfo{
			Hostname: "Cloudflare Edge (HTTP/HTTPS)",
			Address:  cfg.DownloadURL,
		},
		InternetServer: cfg.DownloadURL,
	}

	// Helper to run one HTTPS ping probe
	doPing := func(c context.Context) (float64, string, error) {
		req, err := http.NewRequestWithContext(c, http.MethodGet, cfg.PingURL, nil)
		if err != nil {
			return 0, "", err
		}
		req.Header.Set("User-Agent", "NetPulse/"+protocol.Version)
		t0 := time.Now()
		resp, err := httpClient.Do(req)
		if err != nil {
			return 0, "", err
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		rtt := float64(time.Since(t0).Nanoseconds()) / 1e6
		colo := resp.Header.Get("cf-ray")
		return rtt, colo, nil
	}

	// 1. Warmup TLS connection + Idle latency
	if cb.OnPhase != nil {
		cb.OnPhase("Connecting to Internet speed test endpoint & measuring idle latency...")
	}
	// First request warms DNS + TLS
	_, colo, err := doPing(ctx)
	if err != nil {
		return nil, fmt.Errorf("could not reach %s: %w\n\nTroubleshooting hint:\n"+
			"  -> Check Internet connectivity or corporate proxy (HTTP_PROXY / HTTPS_PROXY).\n"+
			"  -> For internal LAN/WAN testing without Internet, use: netpulse server & netpulse test <server-ip>",
			cfg.PingURL, err)
	}
	if colo != "" {
		res.Server.Hostname = fmt.Sprintf("Cloudflare Edge (%s)", colo)
	}

	if cfg.MeasureLatency {
		idle := make([]float64, 0, 10)
		sent := 0
		for i := 1; i <= 10; i++ {
			sent++
			rtt, _, err := doPing(ctx)
			if err == nil {
				idle = append(idle, rtt)
				if cb.OnIdlePing != nil {
					cb.OnIdlePing(i, 10, rtt)
				}
			}
			time.Sleep(40 * time.Millisecond)
		}
		res.IdleLatency = SummarizeLatencies(idle, sent)
	}

	var loadedMu sync.Mutex
	var loadedSamples []float64
	var loadedSent int
	var ivRttSum float64
	var ivRttCnt int

	startLoadedProber := func(phaseCtx context.Context) *sync.WaitGroup {
		var wg sync.WaitGroup
		if !cfg.MeasureLatency {
			return &wg
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			ticker := time.NewTicker(250 * time.Millisecond)
			defer ticker.Stop()
			for {
				select {
				case <-phaseCtx.Done():
					return
				case <-ticker.C:
					pCtx, cancel := context.WithTimeout(phaseCtx, 2*time.Second)
					rtt, _, err := doPing(pCtx)
					cancel()
					loadedMu.Lock()
					loadedSent++
					if err == nil {
						loadedSamples = append(loadedSamples, rtt)
						ivRttSum += rtt
						ivRttCnt++
					}
					loadedMu.Unlock()
				}
			}
		}()
		return &wg
	}

	// 2. Download phase
	if cb.OnPhase != nil {
		cb.OnPhase(fmt.Sprintf("Testing Internet DOWNLOAD (%d parallel HTTPS streams, %ds)...", cfg.Streams, cfg.DurationSec))
	}

	downPhaseCtx, downCancel := context.WithTimeout(ctx, time.Duration(cfg.DurationSec)*time.Second)
	var downBytes uint64
	var downWG sync.WaitGroup
	downProberWG := startLoadedProber(downPhaseCtx)

	for i := 0; i < cfg.Streams; i++ {
		downWG.Add(1)
		go func() {
			defer downWG.Done()
			buf := make([]byte, 64*1024)
			for {
				select {
				case <-downPhaseCtx.Done():
					return
				default:
				}
				req, err := http.NewRequestWithContext(downPhaseCtx, http.MethodGet, cfg.DownloadURL, nil)
				if err != nil {
					return
				}
				req.Header.Set("User-Agent", "NetPulse/"+protocol.Version)
				resp, err := httpClient.Do(req)
				if err != nil {
					return
				}
				for {
					n, rerr := resp.Body.Read(buf)
					if n > 0 {
						atomic.AddUint64(&downBytes, uint64(n))
					}
					if rerr != nil {
						break
					}
				}
				resp.Body.Close()
			}
		}()
	}

	downStart := time.Now()
	downIntervals := collectInternetIntervals(downPhaseCtx, downStart, cfg.DurationSec, false, &downBytes, &loadedMu, &ivRttSum, &ivRttCnt, cb.OnInterval, 0)
	downCancel()
	downWG.Wait()
	downProberWG.Wait()

	downDur := time.Since(downStart).Seconds()
	if downDur <= 0 {
		downDur = float64(cfg.DurationSec)
	}
	res.Intervals = append(res.Intervals, downIntervals...)
	res.Download = SummarizeIntervals(downIntervals, false, atomic.LoadUint64(&downBytes), downDur, nil)

	// 3. Upload phase
	if !cfg.DownloadOnly && ctx.Err() == nil {
		if cb.OnPhase != nil {
			cb.OnPhase(fmt.Sprintf("Testing Internet UPLOAD (%d parallel HTTPS streams, %ds)...", cfg.Streams, cfg.DurationSec))
		}
		upPhaseCtx, upCancel := context.WithTimeout(ctx, time.Duration(cfg.DurationSec)*time.Second)
		var upBytes uint64
		var upWG sync.WaitGroup
		upProberWG := startLoadedProber(upPhaseCtx)

		chunk := make([]byte, 64*1024)
		for i := range chunk {
			chunk[i] = byte(i)
		}

		for i := 0; i < cfg.Streams; i++ {
			upWG.Add(1)
			go func() {
				defer upWG.Done()
				for {
					select {
					case <-upPhaseCtx.Done():
						return
					default:
					}
					const payloadSize = 8 * 1024 * 1024 // 8 MB per POST
					pr := &countingReader{
						r:       &patternReader{ctx: upPhaseCtx, chunk: chunk, rem: payloadSize},
						counter: &upBytes,
					}
					req, err := http.NewRequestWithContext(upPhaseCtx, http.MethodPost, cfg.UploadURL, pr)
					if err != nil {
						return
					}
					req.ContentLength = payloadSize
					req.Header.Set("Content-Type", "application/octet-stream")
					req.Header.Set("User-Agent", "NetPulse/"+protocol.Version)
					resp, err := httpClient.Do(req)
					if err != nil {
						return
					}
					_, _ = io.Copy(io.Discard, resp.Body)
					resp.Body.Close()
				}
			}()
		}

		upStart := time.Now()
		upIntervals := collectInternetIntervals(upPhaseCtx, upStart, cfg.DurationSec, true, &upBytes, &loadedMu, &ivRttSum, &ivRttCnt, cb.OnInterval, len(downIntervals))
		upCancel()
		upWG.Wait()
		upProberWG.Wait()

		upDur := time.Since(upStart).Seconds()
		if upDur <= 0 {
			upDur = float64(cfg.DurationSec)
		}
		res.Intervals = append(res.Intervals, upIntervals...)
		res.Upload = SummarizeIntervals(upIntervals, true, atomic.LoadUint64(&upBytes), upDur, nil)
	}

	if cfg.MeasureLatency && loadedSent > 0 {
		res.LoadedLatency = SummarizeLatencies(loadedSamples, loadedSent)
	}

	res.Verdict = analysis.Evaluate(res)
	return res, nil
}

type countingReader struct {
	r       io.Reader
	counter *uint64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	if n > 0 {
		atomic.AddUint64(c.counter, uint64(n))
	}
	return n, err
}

func collectInternetIntervals(
	phaseCtx context.Context,
	start time.Time,
	durationSec int,
	isUpload bool,
	counter *uint64,
	rttMu *sync.Mutex,
	rttSum *float64,
	rttCnt *int,
	onInterval func(protocol.IntervalStat),
	indexOffset int,
) []protocol.IntervalStat {
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()

	var stats []protocol.IntervalStat
	var lastBytes uint64
	lastTick := start

	for i := 1; i <= durationSec; i++ {
		select {
		case <-phaseCtx.Done():
			return stats
		case now := <-ticker.C:
			dt := now.Sub(lastTick).Seconds()
			if dt <= 0 {
				dt = 1.0
			}
			cur := atomic.LoadUint64(counter)
			delta := cur - lastBytes
			lastBytes = cur

			var rttAvg float64
			rttMu.Lock()
			if *rttCnt > 0 {
				rttAvg = *rttSum / float64(*rttCnt)
				*rttSum = 0
				*rttCnt = 0
			}
			rttMu.Unlock()

			iv := protocol.IntervalStat{
				Index:       indexOffset + i,
				StartSec:    math.Round(lastTick.Sub(start).Seconds()*10) / 10,
				EndSec:      math.Round(now.Sub(start).Seconds()*10) / 10,
				LoadedRTTMs: rttAvg,
			}
			if isUpload {
				iv.UploadBytes = delta
				iv.UploadBps = float64(delta) * 8.0 / dt
			} else {
				iv.DownloadBytes = delta
				iv.DownloadBps = float64(delta) * 8.0 / dt
			}
			stats = append(stats, iv)
			if onInterval != nil {
				onInterval(iv)
			}
			lastTick = now
		}
	}
	return stats
}
