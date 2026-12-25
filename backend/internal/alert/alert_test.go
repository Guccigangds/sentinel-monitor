package alert

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Guccigangds/sentinel-monitor/backend/internal/audit"
	"github.com/Guccigangds/sentinel-monitor/backend/internal/events"
	"github.com/Guccigangds/sentinel-monitor/backend/internal/metrics"
	"github.com/Guccigangds/sentinel-monitor/backend/internal/notification"
	"github.com/Guccigangds/sentinel-monitor/backend/internal/testutil"
)

func TestNext(t *testing.T) {
	now := time.Now()
	run := func(d time.Duration) Observation {
		return Observation{HasData: true, Breached: true, BreachStart: now.Add(-d), Latest: now}
	}
	healthy, missing := Observation{HasData: true, Latest: now}, Observation{}
	for _, tc := range []struct {
		name   string
		from   State
		o      Observation
		window time.Duration
		want   State
	}{
		{"healthy stays ok", OK, healthy, time.Minute, OK},
		{"short breach is pending", OK, run(30 * time.Second), time.Minute, Pending},
		{"sustained breach fires", Pending, run(time.Minute), time.Minute, Firing},
		{"zero window fires at once", OK, run(0), 0, Firing},
		{"pending recovers silently", Pending, healthy, time.Minute, OK},
		{"firing resolves", Firing, healthy, time.Minute, OK},
		{"firing holds during a fresh run", Firing, run(0), time.Minute, Firing},
		{"missing data keeps ok", OK, missing, 0, OK},
		{"missing data clears pending", Pending, missing, time.Minute, OK},
		{"missing data holds firing", Firing, missing, time.Minute, Firing},
	} {
		if got := Next(tc.from, tc.o, tc.window); got != tc.want {
			t.Errorf("%s: %s -> %s, want %s", tc.name, tc.from, got, tc.want)
		}
	}
}

type fixture struct {
	*testing.T
	pool *pgxpool.Pool
	svc  *Service
	in   *metrics.Ingestor
	host uuid.UUID
}

func setup(t *testing.T) *fixture {
	pool, ctx := testutil.Pool(t), context.Background()
	v, err := notification.NewVault(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	n := notification.NewService(pool, v, notification.NewDiscord([]string{"discord.com"}, nil), slog.New(slog.NewTextHandler(io.Discard, nil)))
	if _, err := n.Create(ctx, notification.Input{Name: "ops", Type: "discord", WebhookURL: "https://discord.com/api/webhooks/1/x", Enabled: true}, audit.Actor{}); err != nil {
		t.Fatal(err)
	}
	f := &fixture{T: t, pool: pool, svc: NewService(pool, events.NewHub(1, 0), n, 2*time.Minute),
		in: metrics.NewIngestor(pool, metrics.Limits{MaxBatch: 100, MaxSeries: 100, MaxAge: time.Hour, MaxFutureSkew: time.Minute})}
	if err := pool.QueryRow(ctx, `INSERT INTO hosts (display_name, status, last_seen_at) VALUES ('web-1', 'online', now()) RETURNING id`).Scan(&f.host); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *fixture) rule(metric, op string, threshold float64, window int) Rule {
	f.Helper()
	r, err := f.svc.CreateRule(context.Background(), input(metric, op, threshold, window), audit.Actor{})
	if err != nil {
		f.Fatal(err)
	}
	return r
}

func input(metric, op string, threshold float64, window int) RuleInput {
	return RuleInput{Name: "rule " + metric, MetricName: metric, Operator: op, Threshold: &threshold, WindowSeconds: &window, Severity: "critical", Enabled: true}
}

// send stores one sample taken ago in the past.
func (f *fixture) send(ago time.Duration, name string, v float64, attrs map[string]string) {
	f.Helper()
	d, _ := metrics.Lookup(name)
	r, err := f.in.Ingest(context.Background(), f.host, &metrics.Batch{HostID: f.host, CollectedAt: time.Now().Add(-ago),
		Metrics: []metrics.Sample{{Name: name, Type: d.Type, Unit: d.Unit, Value: &v, Attributes: attrs}}})
	if err != nil || r.Accepted != 1 {
		f.Fatalf("ingest: %+v %v", r, err)
	}
}

func (f *fixture) evaluate(wantChanges int) {
	f.Helper()
	n, err := f.svc.EvaluateAll(context.Background())
	if err != nil || n != wantChanges {
		f.Fatalf("evaluate: %d changes, want %d, err %v", n, wantChanges, err)
	}
}

func (f *fixture) count(sql string) (n int) {
	f.Helper()
	if err := f.pool.QueryRow(context.Background(), `SELECT count(*) FROM `+sql).Scan(&n); err != nil {
		f.Fatal(err)
	}
	return n
}

var total = map[string]string{"cpu": "total"}

func TestAlertLifecycle(t *testing.T) {
	f := setup(t)
	f.rule("system.cpu.utilization", "gt", 90, 60)
	f.evaluate(0) // no data at all

	f.send(50*time.Second, "system.cpu.utilization", 95, total)
	f.send(20*time.Second, "system.cpu.utilization", 95, total)
	f.send(20*time.Second, "system.cpu.utilization", 100, map[string]string{"cpu": "0"}) // single cores do not count
	f.evaluate(0)
	if f.count(`alert_states WHERE state = 'pending'`) != 1 || f.count(`alert_events`) != 0 {
		t.Fatal("expected pending without an event")
	}
	f.send(85*time.Second, "system.cpu.utilization", 95, total)
	f.evaluate(1)
	for range 3 {
		f.evaluate(0)
	}
	if f.count(`alert_events`) != 1 || f.count(`notification_deliveries`) != 1 {
		t.Error("a continuing condition must produce one event and one notification")
	}
	f.send(0, "system.cpu.utilization", 10, total)
	f.evaluate(1)
	f.evaluate(0)
	if f.count(`alert_events WHERE status = 'resolved' AND resolution_reason = 'recovered' AND observed_value = 10`) != 1 {
		t.Error("event not resolved")
	}
	if f.count(`notification_deliveries`) != 2 || f.count(`alert_states`) != 0 {
		t.Error("expected a resolved notification and no live state")
	}
}

func TestDipAndGapRestartTheWindow(t *testing.T) {
	f := setup(t)
	f.rule("system.cpu.utilization", "gte", 90, 60)
	f.send(100*time.Second, "system.cpu.utilization", 95, total)
	f.send(40*time.Second, "system.cpu.utilization", 50, total) // brief recovery between evaluations
	f.send(30*time.Second, "system.cpu.utilization", 95, total)
	f.send(0, "system.cpu.utilization", 95, total)
	f.evaluate(0)

	f.svc.staleAfter = 20 * time.Second // samples 30 s apart now count as a gap
	if _, err := f.pool.Exec(context.Background(), `DELETE FROM metric_points WHERE value = 50`); err != nil {
		t.Fatal(err)
	}
	f.evaluate(0)
}

func TestMissingDataHoldsAFiringAlert(t *testing.T) {
	f := setup(t)
	f.rule("system.memory.utilization", "gt", 80, 0)
	f.send(time.Second, "system.memory.utilization", 85, nil)
	f.evaluate(1)
	f.svc.staleAfter = time.Millisecond // everything is stale now
	f.evaluate(0)
	if f.count(`alert_events WHERE status = 'firing'`) != 1 {
		t.Error("silence resolved the alert")
	}
}

func TestAnyMountpointBreaches(t *testing.T) {
	f := setup(t)
	f.rule("system.filesystem.utilization", "gt", 90, 0)
	f.send(time.Second, "system.filesystem.utilization", 40, map[string]string{"mountpoint": "/"})
	f.send(time.Second, "system.filesystem.utilization", 97, map[string]string{"mountpoint": "/data"})
	f.evaluate(1)
	if f.count(`alert_events WHERE attributes->>'mountpoint' = '/data' AND observed_value = 97`) != 1 {
		t.Error("event does not name the full filesystem")
	}
}

func TestHeartbeatRule(t *testing.T) {
	f := setup(t)
	f.rule(metrics.HeartbeatAge, "gt", 60, 0)
	f.evaluate(0)
	set := func(ago string) {
		if _, err := f.pool.Exec(context.Background(), `UPDATE hosts SET last_seen_at = now() - $1::interval`, ago); err != nil {
			t.Fatal(err)
		}
	}
	set("2 minutes")
	f.svc.IgnoreSilenceUntil(time.Now().Add(time.Hour))
	f.evaluate(0)
	f.svc.IgnoreSilenceUntil(time.Time{})
	f.evaluate(1)
	set("0 seconds")
	f.evaluate(1)
}

func TestRuleChangesCloseOpenEvents(t *testing.T) {
	f, ctx := setup(t), context.Background()
	r := f.rule("system.memory.utilization", "gt", 80, 0)
	f.send(time.Second, "system.memory.utilization", 85, nil)
	f.evaluate(1)

	in := input("system.memory.utilization", "gt", 80, 0)
	in.Description = "wording only"
	if _, err := f.svc.UpdateRule(ctx, r.ID, in, audit.Actor{}); err != nil || f.count(`alert_events WHERE status = 'firing'`) != 1 {
		t.Fatalf("cosmetic edit closed the event (%v)", err)
	}
	in = input("system.memory.utilization", "gt", 99, 0)
	if _, err := f.svc.UpdateRule(ctx, r.ID, in, audit.Actor{}); err != nil || f.count(`alert_events WHERE resolution_reason = 'rule_changed'`) != 1 {
		t.Fatalf("threshold edit left the event open (%v)", err)
	}
	f.evaluate(0)
	in = input("system.memory.utilization", "gt", 80, 0)
	if _, err := f.svc.UpdateRule(ctx, r.ID, in, audit.Actor{}); err != nil {
		t.Fatal(err)
	}
	f.evaluate(1)
	if err := f.svc.DeleteRule(ctx, r.ID, audit.Actor{}); err != nil {
		t.Fatal(err)
	}
	if f.count(`alert_events WHERE resolution_reason = 'rule_deleted' AND alert_rule_id IS NULL`) != 1 || f.count(`alert_events`) != 2 {
		t.Error("history must survive deletion of the rule")
	}
	if f.count(`notification_deliveries`) != 4 {
		t.Errorf("deliveries = %d, want 4", f.count(`notification_deliveries`))
	}
}

func TestConcurrentEvaluatorsCreateOneEvent(t *testing.T) {
	f := setup(t)
	f.rule("system.memory.utilization", "gt", 80, 0)
	f.send(time.Second, "system.memory.utilization", 85, nil)
	errs := make(chan error, 6)
	for range cap(errs) {
		go func() { _, err := f.svc.EvaluateAll(context.Background()); errs <- err }()
	}
	for range cap(errs) {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}
	if f.count(`alert_events`) != 1 || f.count(`notification_deliveries`) != 1 {
		t.Error("duplicate events")
	}
}

func TestRuleValidation(t *testing.T) {
	for name, mut := range map[string]func(*RuleInput){
		"name": func(r *RuleInput) { r.Name = " " }, "metric_name": func(r *RuleInput) { r.MetricName = "system.network.io" },
		"condition_operator": func(r *RuleInput) { r.Operator = ">" }, "threshold": func(r *RuleInput) { v := 101.0; r.Threshold = &v },
		"evaluation_window_seconds": func(r *RuleInput) { r.WindowSeconds = nil }, "severity": func(r *RuleInput) { r.Severity = "meh" },
	} {
		in := input("system.cpu.utilization", "gt", 90, 0)
		if err := in.validate(); err != nil {
			t.Fatal(err)
		}
		if mut(&in); in.validate() == nil {
			t.Errorf("%s: invalid value accepted", name)
		}
	}
}

func TestFormatValue(t *testing.T) {
	for want, got := range map[string]string{
		"97.3%": formatValue(97.26, "%"), "1m30s": formatValue(90, "s"), "1.5 KiB/s": formatValue(1536, "By/s"), "2.0 GiB": formatValue(2<<30, "By"),
	} {
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}
