package observability

// Metrics for running the service rather than for the product: the database
// pool and its queries, the nightly backup, calls in progress and who is
// connected. They are what the monitoring kit (monitoring/, docs/MONITORING.md)
// draws and alerts on. All of them are cheap: the pool's own counters read on
// scrape, one clock reading per query, and gauges another part of the server
// already computes.

import (
	"context"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/rs/zerolog"
)

var (
	buildInfo = promauto.NewGaugeVec(prometheus.GaugeOpts{
		Name: "teamup_build_info",
		Help: "Always 1, labelled with the version that is running",
	}, []string{"version"})

	dbSlowQueries = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "teamup_db_slow_queries_total",
		Help: "Database statements that took SlowQuery or longer",
	}, []string{"operation"})

	wsUsersConnected = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "teamup_ws_users_connected",
		Help: "People with at least one live connection to this process",
	})

	callsActive = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "teamup_calls_active",
		Help: "Calls in progress",
	})
	callParticipants = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "teamup_call_participants",
		Help: "People in calls in progress",
	})

	backupLastRun = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "teamup_backup_last_run_timestamp_seconds",
		Help: "When the newest nightly backup finished, as Unix time; absent before the first",
	})
	backupLastSuccess = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "teamup_backup_last_success_timestamp_seconds",
		Help: "When the newest backup that reported no problem finished, as Unix time",
	})
	backupLastSize = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "teamup_backup_last_size_bytes",
		Help: "Size of the newest nightly backup's database dump",
	})
)

// SlowQuery is how long a statement may take before it is counted, and logged,
// as slow. Half a second is ten times what the slowest everyday page needs.
const SlowQuery = 500 * time.Millisecond

// SetBuildInfo records the running version.
func SetBuildInfo(version string) {
	buildInfo.Reset()
	buildInfo.WithLabelValues(version).Set(1)
}

// SetWSUsers records how many people have a live connection here.
func SetWSUsers(n int) { wsUsersConnected.Set(float64(n)) }

// SetCalls records the calls in progress and the people in them.
func SetCalls(active, people int) {
	callsActive.Set(float64(active))
	callParticipants.Set(float64(people))
}

// SetBackup records the newest backup. lastSuccess is zero when no backup has
// succeeded yet, and the gauge is then left at 0, which an alert reads as
// "never".
func SetBackup(lastRun, lastSuccess time.Time, sizeBytes int64) {
	backupLastRun.Set(unix(lastRun))
	backupLastSuccess.Set(unix(lastSuccess))
	backupLastSize.Set(float64(sizeBytes))
}

func unix(t time.Time) float64 {
	if t.IsZero() {
		return 0
	}
	return float64(t.UnixNano()) / 1e9
}

// poolCollector reads the pool's own counters when /metrics is scraped, so
// nothing runs between scrapes.
type poolCollector struct {
	pool  *pgxpool.Pool
	descs struct {
		acquired, idle, total, max, constructing *prometheus.Desc
		acquires, waits, waitSeconds, canceled   *prometheus.Desc
	}
}

// RegisterDBPool exposes the pool's connections and how often a request had to
// wait for one: the first sign that the database, not the app, is the limit.
func RegisterDBPool(reg prometheus.Registerer, pool *pgxpool.Pool) error {
	c := &poolCollector{pool: pool}
	d := func(name, help string) *prometheus.Desc {
		return prometheus.NewDesc("teamup_db_pool_"+name, help, nil, nil)
	}
	c.descs.acquired = d("acquired_conns", "Connections in use")
	c.descs.idle = d("idle_conns", "Connections open and idle")
	c.descs.total = d("total_conns", "Connections open")
	c.descs.max = d("max_conns", "Most connections the pool will open")
	c.descs.constructing = d("constructing_conns", "Connections being opened")
	c.descs.acquires = d("acquires_total", "Connections handed out")
	c.descs.waits = d("acquire_waits_total", "Requests that waited because every connection was in use")
	c.descs.waitSeconds = d("acquire_wait_seconds_total", "Time spent waiting for a connection")
	c.descs.canceled = d("acquire_canceled_total", "Requests that gave up waiting for a connection")
	return reg.Register(c)
}

func (c *poolCollector) Describe(ch chan<- *prometheus.Desc) {
	for _, d := range []*prometheus.Desc{c.descs.acquired, c.descs.idle, c.descs.total, c.descs.max,
		c.descs.constructing, c.descs.acquires, c.descs.waits, c.descs.waitSeconds, c.descs.canceled} {
		ch <- d
	}
}

func (c *poolCollector) Collect(ch chan<- prometheus.Metric) {
	s := c.pool.Stat()
	g := func(d *prometheus.Desc, v float64) { ch <- prometheus.MustNewConstMetric(d, prometheus.GaugeValue, v) }
	n := func(d *prometheus.Desc, v float64) {
		ch <- prometheus.MustNewConstMetric(d, prometheus.CounterValue, v)
	}
	g(c.descs.acquired, float64(s.AcquiredConns()))
	g(c.descs.idle, float64(s.IdleConns()))
	g(c.descs.total, float64(s.TotalConns()))
	g(c.descs.max, float64(s.MaxConns()))
	g(c.descs.constructing, float64(s.ConstructingConns()))
	n(c.descs.acquires, float64(s.AcquireCount()))
	n(c.descs.waits, float64(s.EmptyAcquireCount()))
	n(c.descs.waitSeconds, s.AcquireDuration().Seconds())
	n(c.descs.canceled, float64(s.CanceledAcquireCount()))
}

// QueryTracer counts and times every statement, by its kind (select, insert,
// update, delete, other), and logs the slow ones. The log line carries the
// start of the statement's text and never its arguments, which hold the data.
type QueryTracer struct {
	Logger zerolog.Logger
	// Slow is SlowQuery when zero.
	Slow time.Duration
	// now is time.Now outside tests.
	now func() time.Time
}

type queryStart struct {
	at  time.Time
	sql string
}

type queryStartKey struct{}

func (t *QueryTracer) clock() time.Time {
	if t.now != nil {
		return t.now()
	}
	return time.Now()
}

// TraceQueryStart implements pgx.QueryTracer.
func (t *QueryTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	return context.WithValue(ctx, queryStartKey{}, queryStart{at: t.clock(), sql: data.SQL})
}

// TraceQueryEnd implements pgx.QueryTracer.
func (t *QueryTracer) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryEndData) {
	start, ok := ctx.Value(queryStartKey{}).(queryStart)
	if !ok {
		return
	}
	took := t.clock().Sub(start.at)
	op := Operation(start.sql)
	status := "ok"
	if data.Err != nil && data.Err != pgx.ErrNoRows {
		status = "error"
	}
	RecordDBQuery(op, status, took)
	slow := t.Slow
	if slow <= 0 {
		slow = SlowQuery
	}
	if took >= slow {
		dbSlowQueries.WithLabelValues(op).Inc()
		t.Logger.Warn().Str("operation", op).Dur("took", took).Str("sql", statementHead(start.sql)).
			Msg("slow database query")
	}
}

// Operation is a statement's kind, from its first word, so the label has five
// values whatever the statement says. A statement that starts WITH is named by
// what its common table expressions feed, which is usually a select.
func Operation(sql string) string {
	s := strings.TrimSpace(sql)
	for strings.HasPrefix(s, "--") {
		if i := strings.IndexByte(s, '\n'); i >= 0 {
			s = strings.TrimSpace(s[i+1:])
		} else {
			return "other"
		}
	}
	word := s
	if i := strings.IndexFunc(s, func(r rune) bool { return r == ' ' || r == '\n' || r == '\t' || r == '(' }); i >= 0 {
		word = s[:i]
	}
	switch strings.ToLower(word) {
	case "select", "with":
		return "select"
	case "insert":
		return "insert"
	case "update":
		return "update"
	case "delete":
		return "delete"
	}
	return "other"
}

// statementHead is the statement's text, whitespace collapsed, cut at 200
// characters: enough to find it in the code.
func statementHead(sql string) string {
	s := strings.Join(strings.Fields(sql), " ")
	if len(s) > 200 {
		s = s[:200] + "..."
	}
	return s
}
