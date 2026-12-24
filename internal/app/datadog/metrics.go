// Metrics: DogStatsD to the Agent, or gathered for ten seconds and sent to Datadog's API. Histograms are
// distributions, so a dashboard can ask for any percentile.

package datadog

import (
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// flushEvery is how long points are gathered before they are sent.
const flushEvery = 10 * time.Second

// meter takes metric values.
type meter interface {
	add(name, kind string, value float64, tags []string)
	close()
}

// dogstatsd sends to the Agent, a datagram a value. Datadog's own client takes whole numbers only for counts, and the
// cost of a model call is a fraction of a dollar.
type dogstatsd struct {
	c      net.Conn
	base   []string
	socket bool
}

// socketWait is how long a value may wait for a full Unix socket before it is dropped. UDP never waits.
const socketWait = 5 * time.Millisecond

// newDogstatsd makes the client, which never waits for an Agent. Of a name's addresses it takes the IPv4 one if there
// is one, because an Agent may not listen on ::1 and UDP does not tell.
func newDogstatsd(s settings) (dogstatsd, error) {
	network, addr := "udp", strings.TrimPrefix(s.statsd, "udp://")
	if p, ok := strings.CutPrefix(s.statsd, "unix://"); ok {
		network, addr = "unixgram", p
	} else if a, err := net.ResolveUDPAddr("udp", addr); err == nil {
		addr = a.String()
	}
	c, err := net.Dial(network, addr)
	return dogstatsd{c: c, base: s.tags(), socket: network == "unixgram"}, err
}

// types are the letters DogStatsD has for the kinds of the catalogue.
var types = map[string]string{"count": "c", "gauge": "g", "histogram": "d"}

// add sends a value. One that nobody receives is lost.
func (d dogstatsd) add(name, kind string, value float64, tags []string) {
	if d.socket {
		_ = d.c.SetWriteDeadline(time.Now().Add(socketWait))
	}
	_, _ = fmt.Fprintf(d.c, "%s:%s|%s|#%s\n", name, strconv.FormatFloat(value, 'f', -1, 64), types[kind],
		strings.Join(append(tags, d.base...), ","))
}

// close closes the socket.
func (d dogstatsd) close() {
	_ = d.c.Close()
}

// leastCount is the smallest count that is sent. Datadog showed 0 for counts below about 0.0001, and a call to a small
// model costs less than that in dollars.
const leastCount = 0.001

// small keeps counts that are too small to send, each until it reaches leastCount.
type small struct {
	mu   sync.Mutex
	held map[series]float64
}

// add takes a count and returns what to send now: 0 while it is too small, else everything held.
func (s *small) add(name string, tags []string, value float64) float64 {
	slices.Sort(tags)
	k := series{name, strings.Join(tags, ",")}
	s.mu.Lock()
	defer s.mu.Unlock()
	if value += s.held[k]; value >= leastCount {
		delete(s.held, k)
		return value
	}
	if s.held == nil {
		s.held = map[series]float64{}
	}
	s.held[k] = value
	return 0
}

// each hands over what is still held, once.
func (s *small) each(send func(name string, tags []string, value float64)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, v := range s.held {
		if v > 0 {
			send(k.name, strings.Split(k.tags, ","), v)
		}
	}
	s.held = nil
}

// series is a metric with one set of tags.
type series struct{ name, tags string }

// api gathers points for Datadog's API.
type api struct {
	host, key string
	base      []string
	stop      chan struct{}
	mu        sync.Mutex
	counts    map[series]float64
	gauges    map[series]float64
	dists     map[series][]float64
}

// newAPI starts gathering.
func newAPI(host string, s settings) *api {
	a := &api{host: host, key: s.key, base: s.tags(), stop: make(chan struct{}), counts: map[series]float64{},
		gauges: map[series]float64{}, dists: map[series][]float64{}}
	go a.run()
	return a
}

// add gathers a value.
func (a *api) add(name, kind string, value float64, tags []string) {
	slices.Sort(tags)
	k := series{name, strings.Join(tags, ",")}
	a.mu.Lock()
	defer a.mu.Unlock()
	switch kind {
	case "count":
		a.counts[k] += value
	case "gauge":
		a.gauges[k] = value
	default:
		a.dists[k] = append(a.dists[k], value)
	}
}

// run sends every ten seconds until close.
func (a *api) run() {
	t := time.NewTicker(flushEvery)
	defer t.Stop()
	for {
		select {
		case <-t.C:
			a.flush()
		case <-a.stop:
			return
		}
	}
}

// point is one series as Datadog's API takes it: points are [time, value] pairs, a distribution's value is a list.
type point struct {
	Metric   string   `json:"metric"`
	Points   [][2]any `json:"points"`
	Type     string   `json:"type,omitempty"`
	Interval int      `json:"interval,omitempty"`
	Tags     []string `json:"tags"`
}

// point makes the entry of a series.
func (a *api) point(k series, value any) point {
	tags := slices.Clone(a.base)
	if k.tags != "" {
		tags = append(tags, strings.Split(k.tags, ",")...)
	}
	return point{Metric: k.name, Points: [][2]any{{time.Now().Unix(), value}}, Tags: tags}
}

// flush sends what was gathered. What cannot be sent is lost.
func (a *api) flush() {
	a.mu.Lock()
	counts, gauges, dists := a.counts, a.gauges, a.dists
	a.counts, a.gauges, a.dists = map[series]float64{}, map[series]float64{}, map[series][]float64{}
	a.mu.Unlock()
	var plain, distributions []point
	for k, v := range counts {
		p := a.point(k, v)
		p.Type, p.Interval = "count", int(flushEvery.Seconds())
		plain = append(plain, p)
	}
	for k, v := range gauges {
		p := a.point(k, v)
		p.Type = "gauge"
		plain = append(plain, p)
	}
	for k, v := range dists {
		distributions = append(distributions, a.point(k, v))
	}
	if len(plain) > 0 {
		_ = post(a.host+"/api/v1/series", a.key, map[string]any{"series": plain})
	}
	if len(distributions) > 0 {
		_ = post(a.host+"/api/v1/distribution_points", a.key, map[string]any{"series": distributions})
	}
}

// close sends what is left.
func (a *api) close() {
	close(a.stop)
	a.flush()
}
