package observability

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

var histogramBounds = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.2, 0.5, 1, 2.5, 5}

type histogram struct {
	buckets []uint64
	count   uint64
	sum     float64
}

func newHistogram() histogram {
	return histogram{buckets: make([]uint64, len(histogramBounds))}
}

func (h *histogram) observe(value float64) {
	h.count++
	h.sum += value
	for i, bound := range histogramBounds {
		if value <= bound {
			h.buckets[i]++
			break
		}
	}
}

type httpKey struct {
	method string
	route  string
	status int
}

type httpStats struct {
	count     uint64
	latencies histogram
}

type callbackStats struct {
	count     uint64
	latencies histogram
}

type partnerKey struct {
	protocol string
	status   int
}

type partnerStats struct {
	count     uint64
	latencies histogram
}

type Metrics struct {
	mu                      sync.Mutex
	http                    map[httpKey]*httpStats
	callbacks               map[string]*callbackStats
	partners                map[partnerKey]*partnerStats
	eventProcessing         histogram
	eventProcessingFailures uint64
	eventQueueDepth         int
	callbackQueueDepth      int
}

func NewMetrics() *Metrics {
	return &Metrics{
		http:            make(map[httpKey]*httpStats),
		callbacks:       make(map[string]*callbackStats),
		partners:        make(map[partnerKey]*partnerStats),
		eventProcessing: newHistogram(),
	}
}

func (m *Metrics) ObserveHTTP(method, route string, status int, duration time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := httpKey{method: normalizedMethod(method), route: route, status: status}
	stats := m.http[key]
	if stats == nil {
		stats = &httpStats{latencies: newHistogram()}
		m.http[key] = stats
	}
	stats.count++
	stats.latencies.observe(duration.Seconds())
}

func normalizedMethod(method string) string {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut,
		http.MethodPatch, http.MethodDelete, http.MethodOptions, http.MethodTrace, http.MethodConnect:
		return method
	default:
		return "OTHER"
	}
}

func (m *Metrics) ObserveCallbackAttempt(outcome string, duration time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	stats := m.callbacks[outcome]
	if stats == nil {
		stats = &callbackStats{latencies: newHistogram()}
		m.callbacks[outcome] = stats
	}
	stats.count++
	stats.latencies.observe(duration.Seconds())
}

func (m *Metrics) ObservePartnerRequest(protocol string, status int, duration time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := partnerKey{protocol: protocol, status: status}
	stats := m.partners[key]
	if stats == nil {
		stats = &partnerStats{latencies: newHistogram()}
		m.partners[key] = stats
	}
	stats.count++
	stats.latencies.observe(duration.Seconds())
}

func (m *Metrics) ObserveEventProcessing(duration time.Duration, failed bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.eventProcessing.observe(duration.Seconds())
	if failed {
		m.eventProcessingFailures++
	}
}

func (m *Metrics) SetQueueDepth(eventDepth, callbackDepth int) {
	m.mu.Lock()
	m.eventQueueDepth = eventDepth
	m.callbackQueueDepth = callbackDepth
	m.mu.Unlock()
}

func (m *Metrics) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	m.mu.Lock()
	var output strings.Builder
	writeHeader(&output, "rewardflow_http_requests_total", "Completed HTTP requests.")
	writeHeader(&output, "rewardflow_http_request_duration_seconds", "HTTP request duration in seconds.")
	writeHeader(&output, "rewardflow_callback_attempts_total", "Callback delivery attempts by outcome.")
	writeHeader(&output, "rewardflow_callback_duration_seconds", "Callback attempt duration in seconds.")
	writeHeader(&output, "rewardflow_partner_requests_total", "Partner payout requests by protocol and HTTP status.")
	writeHeader(&output, "rewardflow_partner_request_duration_seconds", "Partner payout request duration in seconds.")
	writeHeader(&output, "rewardflow_event_processing_duration_seconds", "Event processing duration in seconds.")
	writeHeader(&output, "rewardflow_event_processing_failures_total", "Event processing failures.")
	writeHeader(&output, "rewardflow_event_queue_depth", "Current in-process event queue depth.")
	writeHeader(&output, "rewardflow_callback_queue_depth", "Current pending callback delivery count.")

	for key, stats := range m.http {
		labels := fmt.Sprintf(`method=%s,route=%s,status=%s`,
			strconv.Quote(key.method), strconv.Quote(key.route), strconv.Quote(strconv.Itoa(key.status)))
		fmt.Fprintf(&output, "rewardflow_http_requests_total{%s} %d\n", labels, stats.count)
		writeHistogram(&output, "rewardflow_http_request_duration_seconds", labels, &stats.latencies)
	}
	for outcome, stats := range m.callbacks {
		labels := "outcome=" + strconv.Quote(outcome)
		fmt.Fprintf(&output, "rewardflow_callback_attempts_total{%s} %d\n", labels, stats.count)
		writeHistogram(&output, "rewardflow_callback_duration_seconds", labels, &stats.latencies)
	}
	for key, stats := range m.partners {
		labels := fmt.Sprintf(`protocol=%s,status=%s`,
			strconv.Quote(key.protocol), strconv.Quote(strconv.Itoa(key.status)))
		fmt.Fprintf(&output, "rewardflow_partner_requests_total{%s} %d\n", labels, stats.count)
		writeHistogram(&output, "rewardflow_partner_request_duration_seconds", labels, &stats.latencies)
	}
	writeHistogram(&output, "rewardflow_event_processing_duration_seconds", "", &m.eventProcessing)
	fmt.Fprintf(&output, "rewardflow_event_processing_failures_total %d\n", m.eventProcessingFailures)
	fmt.Fprintf(&output, "rewardflow_event_queue_depth %d\n", m.eventQueueDepth)
	fmt.Fprintf(&output, "rewardflow_callback_queue_depth %d\n", m.callbackQueueDepth)
	body := output.String()
	m.mu.Unlock()
	_, _ = w.Write([]byte(body))
}

func writeHeader(output *strings.Builder, name, help string) {
	fmt.Fprintf(output, "# HELP %s %s\n# TYPE %s %s\n", name, help, name, metricType(name))
}

func metricType(name string) string {
	if strings.HasSuffix(name, "_total") {
		return "counter"
	}
	if strings.HasSuffix(name, "_depth") {
		return "gauge"
	}
	return "histogram"
}

func writeHistogram(output *strings.Builder, name, labels string, value *histogram) {
	cumulative := uint64(0)
	for i, bound := range histogramBounds {
		cumulative += value.buckets[i]
		bucketLabels := `le=` + strconv.Quote(strconv.FormatFloat(bound, 'f', -1, 64))
		if labels != "" {
			bucketLabels = labels + "," + bucketLabels
		}
		fmt.Fprintf(output, "%s_bucket{%s} %d\n", name, bucketLabels, cumulative)
	}
	bucketLabels := `le="+Inf"`
	if labels != "" {
		bucketLabels = labels + "," + bucketLabels
	}
	fmt.Fprintf(output, "%s_bucket{%s} %d\n", name, bucketLabels, value.count)
	suffix := ""
	if labels != "" {
		suffix = "{" + labels + "}"
	}
	fmt.Fprintf(output, "%s_count%s %d\n%s_sum%s %g\n", name, suffix, value.count, name, suffix, value.sum)
}

var _ http.Handler = (*Metrics)(nil)
