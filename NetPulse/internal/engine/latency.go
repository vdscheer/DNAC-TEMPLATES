package engine

import (
	"math"
	"sort"
	"sync"
	"time"

	"netpulse/internal/protocol"
)

// SummarizeLatencies computes min, avg, percentiles (p50/p95/p99), max, jitter, and loss%.
func SummarizeLatencies(samplesMs []float64, sent int) *protocol.LatencySummary {
	if sent < len(samplesMs) {
		sent = len(samplesMs)
	}
	res := &protocol.LatencySummary{
		Samples: len(samplesMs),
		Sent:    sent,
		Lost:    sent - len(samplesMs),
	}
	if sent > 0 {
		res.LossPct = float64(res.Lost) / float64(sent) * 100.0
	}
	if len(samplesMs) == 0 {
		return res
	}

	var sum float64
	var jitterSum float64
	for i, v := range samplesMs {
		sum += v
		if i > 0 {
			jitterSum += math.Abs(v - samplesMs[i-1])
		}
	}
	res.AvgMs = sum / float64(len(samplesMs))
	if len(samplesMs) > 1 {
		res.JitterMs = jitterSum / float64(len(samplesMs)-1)
	}

	sorted := make([]float64, len(samplesMs))
	copy(sorted, samplesMs)
	sort.Float64s(sorted)

	res.MinMs = sorted[0]
	res.MaxMs = sorted[len(sorted)-1]
	res.P50Ms = percentile(sorted, 50)
	res.P95Ms = percentile(sorted, 95)
	res.P99Ms = percentile(sorted, 99)
	return res
}

func percentile(sorted []float64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	if len(sorted) == 1 {
		return sorted[0]
	}
	rank := (p / 100.0) * float64(len(sorted)-1)
	lo := int(math.Floor(rank))
	hi := int(math.Ceil(rank))
	if lo == hi {
		return sorted[lo]
	}
	frac := rank - float64(lo)
	return sorted[lo] + frac*(sorted[hi]-sorted[lo])
}

// SummarizeIntervals builds a DirectionSummary from non-omitted intervals.
func SummarizeIntervals(intervals []protocol.IntervalStat, isUpload bool, totalBytes uint64, durSec float64, udp *protocol.UDPSummary) *protocol.DirectionSummary {
	ds := &protocol.DirectionSummary{
		Bytes:       totalBytes,
		DurationSec: durSec,
		UDP:         udp,
	}
	if durSec > 0 {
		ds.AvgBps = float64(totalBytes) * 8.0 / durSec
	}

	var rates []float64
	for _, iv := range intervals {
		if iv.Omitted {
			continue
		}
		var r float64
		if isUpload {
			r = iv.UploadBps
		} else {
			r = iv.DownloadBps
		}
		if r > 0 {
			rates = append(rates, r)
		}
	}

	if len(rates) == 0 {
		ds.PeakBps = ds.AvgBps
		ds.MinBps = ds.AvgBps
		ds.MedianBps = ds.AvgBps
		return ds
	}

	sorted := make([]float64, len(rates))
	copy(sorted, rates)
	sort.Float64s(sorted)

	ds.MinBps = sorted[0]
	ds.PeakBps = sorted[len(sorted)-1]
	ds.MedianBps = percentile(sorted, 50)

	var mean float64
	for _, r := range rates {
		mean += r
	}
	mean /= float64(len(rates))

	var variance float64
	for _, r := range rates {
		d := r - mean
		variance += d * d
	}
	ds.StdDevBps = math.Sqrt(variance / float64(len(rates)))
	if mean > 0 {
		ds.CVPct = (ds.StdDevBps / mean) * 100.0
	}
	return ds
}

// UDPTracker tracks received UDP packets, sequence gaps, out-of-order deliveries,
// and RFC 3550 smoothed inter-arrival jitter.
type UDPTracker struct {
	mu           sync.Mutex
	initialized  bool
	firstSeq     uint64
	maxSeq       uint64
	received     uint64
	outOfOrder   uint64
	bytes        uint64
	prevTransit  float64
	jitterNs     float64
	hasTransit   bool

	// Per-interval snapshot state
	lastSnapRecv uint64
	lastSnapMax  uint64
	lastSnapByte uint64
}

// Record logs one received UDP datagram.
func (t *UDPTracker) Record(seq uint64, sendTimeNs int64, pktBytes int, recvTimeNs int64) {
	t.mu.Lock()
	defer t.mu.Unlock()

	t.received++
	t.bytes += uint64(pktBytes)

	if !t.initialized {
		t.initialized = true
		t.firstSeq = seq
		t.maxSeq = seq
		t.lastSnapMax = seq
	} else {
		if seq > t.maxSeq {
			t.maxSeq = seq
		} else if seq < t.maxSeq {
			t.outOfOrder++
		}
	}

	// RFC 3550 jitter estimator: J = J + (|D(i-1,i)| - J)/16
	transit := float64(recvTimeNs - sendTimeNs)
	if !t.hasTransit {
		t.hasTransit = true
		t.prevTransit = transit
	} else {
		d := math.Abs(transit - t.prevTransit)
		t.prevTransit = transit
		t.jitterNs += (d - t.jitterNs) / 16.0
	}
}

// IntervalDelta returns bytes, received, estimated lost, and current jitter (ms) since last snapshot.
func (t *UDPTracker) IntervalDelta() (bytes uint64, recv uint64, lost uint64, jitterMs float64) {
	t.mu.Lock()
	defer t.mu.Unlock()

	bytes = t.bytes - t.lastSnapByte
	recv = t.received - t.lastSnapRecv
	if t.initialized && t.maxSeq >= t.lastSnapMax {
		expected := t.maxSeq - t.lastSnapMax
		if expected > recv {
			lost = expected - recv
		}
	}
	t.lastSnapByte = t.bytes
	t.lastSnapRecv = t.received
	t.lastSnapMax = t.maxSeq
	jitterMs = t.jitterNs / 1e6
	return bytes, recv, lost, jitterMs
}

// Summary returns the final UDP quality summary.
// If knownSent > 0, it uses knownSent as the authoritative sent count.
func (t *UDPTracker) Summary(knownSent uint64) (uint64, *protocol.UDPSummary) {
	t.mu.Lock()
	defer t.mu.Unlock()

	expected := knownSent
	if expected == 0 && t.initialized && t.maxSeq >= t.firstSeq {
		expected = (t.maxSeq - t.firstSeq) + 1
	}
	if expected < t.received {
		expected = t.received
	}
	lost := uint64(0)
	if expected > t.received {
		lost = expected - t.received
	}
	lossPct := 0.0
	if expected > 0 {
		lossPct = float64(lost) / float64(expected) * 100.0
	}
	return t.bytes, &protocol.UDPSummary{
		PacketsSent:     expected,
		PacketsReceived: t.received,
		PacketsLost:     lost,
		OutOfOrder:      t.outOfOrder,
		LossPct:         lossPct,
		JitterMs:        t.jitterNs / 1e6,
	}
}

// Pacer smoothly enforces a target bits-per-second rate across sends without spinning CPU.
type Pacer struct {
	bps       float64
	start     time.Time
	bytesSent float64
}

// NewPacer returns a rate pacer. bps <= 0 means unlimited (no pacing).
func NewPacer(bps int64) *Pacer {
	return &Pacer{
		bps:   float64(bps),
		start: time.Now(),
	}
}

// Wait blocks until sending n bytes stays within the target bitrate.
func (p *Pacer) Wait(n int, stop <-chan struct{}) bool {
	if p.bps <= 0 {
		return true
	}
	p.bytesSent += float64(n)
	targetElapsed := time.Duration((p.bytesSent * 8.0 / p.bps) * float64(time.Second))
	actualElapsed := time.Since(p.start)
	sleep := targetElapsed - actualElapsed
	if sleep <= 200*time.Microsecond {
		return true
	}
	// Cap single sleep so stop signals remain responsive
	if sleep > 50*time.Millisecond {
		timer := time.NewTimer(50 * time.Millisecond)
		defer timer.Stop()
		for {
			select {
			case <-stop:
				return false
			case <-timer.C:
				rem := targetElapsed - time.Since(p.start)
				if rem <= 200*time.Microsecond {
					return true
				}
				if rem > 50*time.Millisecond {
					rem = 50 * time.Millisecond
				}
				timer.Reset(rem)
			}
		}
	}
	timer := time.NewTimer(sleep)
	defer timer.Stop()
	select {
	case <-stop:
		return false
	case <-timer.C:
		return true
	}
}
