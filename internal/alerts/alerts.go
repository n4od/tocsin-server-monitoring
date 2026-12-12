// Package alerts evaluates threshold rules, maintains the pending/firing
// state machine and turns fired rules into incidents with notifications.
package alerts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/n4od/tocsin-server-monitoring/internal/config"
	"github.com/n4od/tocsin-server-monitoring/internal/store"
)

// Supported metrics. Device-scoped metrics use rule.Target to select a mount,
// interface or block device; an empty target aggregates all devices.
const (
	MetricNodeOffline = "node_offline"
	MetricCPU         = "cpu_pct"
	MetricLoad1       = "load1"
	MetricLoad5       = "load5"
	MetricLoad15      = "load15"
	MetricMem         = "mem_pct"
	MetricSwap        = "swap_pct"
	MetricDisk        = "disk_pct"
	MetricNetRx       = "net_rx_bps"
	MetricNetTx       = "net_tx_bps"
	MetricDiskRead    = "disk_read_bps"
	MetricDiskWrite   = "disk_write_bps"
	MetricReadIOPS    = "disk_read_iops"
	MetricWriteIOPS   = "disk_write_iops"
)

// Operators accepted by the evaluator.
const (
	OpGT  = ">"
	OpGTE = ">="
	OpLT  = "<"
	OpLTE = "<="
	OpEQ  = "=="
	OpNEQ = "!="
)

var operators = map[string]bool{
	OpGT: true, OpGTE: true, OpLT: true, OpLTE: true, OpEQ: true, OpNEQ: true,
}

var metrics = map[string]bool{
	MetricNodeOffline: true,
	MetricCPU:         true,
	MetricLoad1:       true,
	MetricLoad5:       true,
	MetricLoad15:      true,
	MetricMem:         true,
	MetricSwap:        true,
	MetricDisk:        true,
	MetricNetRx:       true,
	MetricNetTx:       true,
	MetricDiskRead:    true,
	MetricDiskWrite:   true,
	MetricReadIOPS:    true,
	MetricWriteIOPS:   true,
}

// ValidOperator reports whether op is supported.
func ValidOperator(op string) bool { return operators[op] }

// ValidMetric reports whether metric is supported.
func ValidMetric(metric string) bool { return metrics[metric] }

// DeviceMetric reports whether the metric is scoped to a mount/interface.
func DeviceMetric(metric string) bool {
	switch metric {
	case MetricDisk, MetricNetRx, MetricNetTx, MetricDiskRead, MetricDiskWrite,
		MetricReadIOPS, MetricWriteIOPS:
		return true
	default:
		return false
	}
}

// Options configures the evaluator and the notification dispatcher.
type Options struct {
	EvaluateEvery time.Duration
	OfflineAfter  time.Duration
	QuietHours    string
	DeadmanURL    string
	DeadmanEvery  time.Duration
	HubURL        string
}

// Engine evaluates rules and delivers notifications.
type Engine struct {
	store *store.Store
	log   *slog.Logger
	opts  Options

	now        func() time.Time
	httpClient *http.Client
}

// Result summarises one evaluation pass.
type Result struct {
	Evaluated int `json:"evaluated"`
	Fired     int `json:"fired"`
	Resolved  int `json:"resolved"`
}

// New returns an Engine. The caller starts it with Run.
func New(st *store.Store, log *slog.Logger, opts Options) *Engine {
	if opts.EvaluateEvery <= 0 {
		opts.EvaluateEvery = 15 * time.Second
	}
	if opts.OfflineAfter <= 0 {
		opts.OfflineAfter = time.Minute
	}
	if opts.DeadmanEvery <= 0 {
		opts.DeadmanEvery = time.Minute
	}
	return &Engine{store: st, log: log, opts: opts, now: time.Now,
		httpClient: &http.Client{Timeout: 10 * time.Second}}
}

// Run evaluates rules, dispatches notifications and sends the dead-man's
// heartbeat until ctx is cancelled.
func (e *Engine) Run(ctx context.Context) {
	go e.loop(ctx, "evaluate", e.opts.EvaluateEvery, func(ctx context.Context) error {
		res, err := e.Evaluate(ctx)
		if err != nil {
			return err
		}
		if res.Fired > 0 || res.Resolved > 0 {
			e.log.Info("alert evaluation", "rules", res.Evaluated,
				"fired", res.Fired, "resolved", res.Resolved)
		}
		return nil
	})

	go e.loop(ctx, "notify", 5*time.Second, func(ctx context.Context) error {
		return e.Dispatch(ctx)
	})

	if e.opts.DeadmanURL != "" {
		go e.loop(ctx, "deadman", e.opts.DeadmanEvery, func(ctx context.Context) error {
			return e.sendHeartbeat(ctx)
		})
	}
}

func (e *Engine) loop(ctx context.Context, name string, interval time.Duration, fn func(context.Context) error) {
	run := func() {
		jobCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		if err := fn(jobCtx); err != nil && ctx.Err() == nil {
			e.log.ErrorContext(ctx, "alert job failed", "job", name, "error", err)
		}
	}
	run()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			run()
		}
	}
}

// Evaluate runs one pass over every enabled rule and matching node.
func (e *Engine) Evaluate(ctx context.Context) (Result, error) {
	var result Result

	rules, err := e.store.ListRules(ctx)
	if err != nil {
		return result, err
	}
	nodes, err := e.store.AllNodes(ctx)
	if err != nil {
		return result, err
	}

	now := e.now().Unix()
	for i := range rules {
		rule := &rules[i]
		if !rule.Enabled {
			continue
		}
		for j := range nodes {
			node := &nodes[j]
			if !ruleMatchesNode(rule, node) {
				continue
			}
			value, ok := e.metricValue(ctx, rule, node, now)
			if !ok {
				continue
			}
			result.Evaluated++

			st, err := e.store.RuleState(ctx, rule.ID, node.ID)
			if errors.Is(err, store.ErrNotFound) {
				st = &store.RuleState{RuleID: rule.ID, NodeID: node.ID, Status: store.RuleStateOK}
			} else if err != nil {
				return result, err
			}

			next, fire, resolve := advance(st, rule, value, now)
			if fire {
				result.Fired++
				if err := e.fire(ctx, rule, node, value, now); err != nil {
					return result, err
				}
			} else if resolve {
				result.Resolved++
				if err := e.resolve(ctx, rule, node, value, now); err != nil {
					return result, err
				}
			}
			if err := e.store.SaveRuleState(ctx, &next); err != nil {
				return result, err
			}
		}
	}
	return result, nil
}

// advance implements the state machine. It returns the new state and whether
// an incident should open or resolve. It is pure so it can be unit tested
// without a database.
func advance(prev *store.RuleState, rule *store.AlertRule, value float64, now int64) (store.RuleState, bool, bool) {
	next := *prev
	next.RuleID = rule.ID
	next.NodeID = prev.NodeID
	next.LastValue = value
	next.LastEvalAt = now

	violating := compare(rule.Operator, value, rule.Threshold)
	if prev.Status == store.RuleStateFiring && rule.Hysteresis > 0 {
		violating = compare(rule.Operator, value, resolveThreshold(rule))
	}

	if !violating {
		if prev.Status == store.RuleStateFiring {
			next.Status = store.RuleStateOK
			next.PendingSince = 0
			next.FiringSince = 0
			next.LastResolvedAt = now
			return next, false, true
		}
		next.Status = store.RuleStateOK
		next.PendingSince = 0
		next.FiringSince = 0
		return next, false, false
	}

	if prev.Status == store.RuleStateFiring {
		return next, false, false
	}

	// Cooldown suppresses refiring immediately after a resolve.
	if rule.CooldownSeconds > 0 && prev.LastResolvedAt > 0 &&
		now-prev.LastResolvedAt < rule.CooldownSeconds {
		next.Status = store.RuleStateOK
		next.PendingSince = 0
		return next, false, false
	}

	if rule.ForSeconds <= 0 {
		next.Status = store.RuleStateFiring
		next.FiringSince = now
		next.PendingSince = 0
		return next, true, false
	}

	if prev.Status == store.RuleStatePending && now-prev.PendingSince >= rule.ForSeconds {
		next.Status = store.RuleStateFiring
		next.FiringSince = now
		next.PendingSince = 0
		return next, true, false
	}

	next.Status = store.RuleStatePending
	next.FiringSince = 0
	if prev.Status != store.RuleStatePending {
		next.PendingSince = now
	}
	return next, false, false
}

// resolveThreshold applies hysteresis in the recovery direction.
func resolveThreshold(rule *store.AlertRule) float64 {
	switch rule.Operator {
	case OpGT, OpGTE:
		return rule.Threshold - rule.Hysteresis
	case OpLT, OpLTE:
		return rule.Threshold + rule.Hysteresis
	default:
		return rule.Threshold
	}
}

func compare(op string, value, threshold float64) bool {
	switch op {
	case OpGT:
		return value > threshold
	case OpGTE:
		return value >= threshold
	case OpLT:
		return value < threshold
	case OpLTE:
		return value <= threshold
	case OpEQ:
		return value == threshold
	case OpNEQ:
		return value != threshold
	default:
		return false
	}
}

func (e *Engine) metricValue(ctx context.Context, rule *store.AlertRule, node *store.Node, now int64) (float64, bool) {
	if rule.Metric == MetricNodeOffline {
		return e.offlineValue(node, now), true
	}

	sample, err := e.store.LatestSample(ctx, node.ID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return 0, false
		}
		e.log.Debug("alert metric: latest sample", "node", node.Name, "error", err)
		return 0, false
	}

	switch rule.Metric {
	case MetricCPU:
		return sample.CPUPercent, true
	case MetricLoad1:
		return sample.Load1, true
	case MetricLoad5:
		return sample.Load5, true
	case MetricLoad15:
		return sample.Load15, true
	case MetricMem:
		if sample.MemTotal == 0 {
			return 0, false
		}
		return float64(sample.MemUsed) / float64(sample.MemTotal) * 100, true
	case MetricSwap:
		if sample.SwapTotal == 0 {
			return 0, true
		}
		return float64(sample.SwapUsed) / float64(sample.SwapTotal) * 100, true
	}

	switch rule.Metric {
	case MetricDisk:
		disks, err := e.store.LatestDisks(ctx, node.ID)
		if err != nil {
			e.log.Debug("alert metric: disks", "node", node.Name, "error", err)
			return 0, false
		}
		best, found := 0.0, false
		for _, d := range disks {
			if rule.Target != "" && d.Mount != rule.Target {
				continue
			}
			if !found || d.UsedPct > best {
				best, found = d.UsedPct, true
			}
		}
		return best, found
	case MetricNetRx, MetricNetTx:
		nets, err := e.store.LatestNetworks(ctx, node.ID)
		if err != nil {
			e.log.Debug("alert metric: networks", "node", node.Name, "error", err)
			return 0, false
		}
		sum, found := 0.0, false
		for _, n := range nets {
			if rule.Target != "" && n.Interface != rule.Target {
				continue
			}
			found = true
			if rule.Metric == MetricNetRx {
				sum += n.RxBps
			} else {
				sum += n.TxBps
			}
		}
		return sum, found
	default:
		ios, err := e.store.LatestDiskIO(ctx, node.ID)
		if err != nil {
			e.log.Debug("alert metric: disk io", "node", node.Name, "error", err)
			return 0, false
		}
		sum, found := 0.0, false
		for _, d := range ios {
			if rule.Target != "" && d.Device != rule.Target {
				continue
			}
			found = true
			switch rule.Metric {
			case MetricDiskRead:
				sum += d.ReadBps
			case MetricDiskWrite:
				sum += d.WriteBps
			case MetricReadIOPS:
				sum += d.ReadIOPS
			case MetricWriteIOPS:
				sum += d.WriteIOPS
			}
		}
		return sum, found
	}
}

func (e *Engine) offlineValue(node *store.Node, now int64) float64 {
	if node.Status == store.NodeDisabled || node.Status == store.NodePending {
		return 0
	}
	if node.Status == store.NodeOffline {
		return 1
	}
	if node.LastSeenAt != nil && now-*node.LastSeenAt > int64(e.opts.OfflineAfter.Seconds()) {
		return 1
	}
	return 0
}

func ruleMatchesNode(rule *store.AlertRule, node *store.Node) bool {
	switch rule.Scope {
	case store.RuleScopeGlobal, "":
		return true
	case store.RuleScopeNode:
		return rule.NodeID != "" && rule.NodeID == node.ID
	case store.RuleScopeLabel:
		return labelsMatch(rule.Labels, node.Labels)
	default:
		return false
	}
}

func labelsMatch(want, have map[string]string) bool {
	if len(want) == 0 {
		return true
	}
	for k, v := range want {
		if have[k] != v {
			return false
		}
	}
	return true
}

func (e *Engine) fire(ctx context.Context, rule *store.AlertRule, node *store.Node, value float64, now int64) error {
	var snapshot json.RawMessage
	if nctx, err := e.store.ContextForNode(ctx, node.ID, now); err == nil {
		if b, err := json.Marshal(nctx); err == nil {
			snapshot = b
		}
	}

	summary := fmt.Sprintf("observed %s (threshold %s %s)", formatValue(rule.Metric, value), rule.Operator, formatValue(rule.Metric, rule.Threshold))
	inc := &store.Incident{
		RuleID:    rule.ID,
		NodeID:    node.ID,
		Severity:  rule.Severity,
		Title:     incidentTitle(rule, node),
		Summary:   summary,
		Value:     value,
		Snapshot:  snapshot,
		StartedAt: now,
	}

	opened, active, err := e.store.OpenIncident(ctx, inc)
	if err != nil {
		return err
	}
	if !opened {
		// Already firing: refresh the observation without a duplicate incident.
		if active != nil {
			if err := e.store.UpdateIncidentValue(ctx, active.ID, value, summary, snapshot, now); err != nil {
				return err
			}
			return nil
		}
		return nil
	}

	e.log.Warn("incident opened", "rule", rule.Name, "node", node.Name,
		"severity", rule.Severity, "value", value)
	if err := e.store.AddIncidentEvent(ctx, inc.ID, "opened", "", summary, now); err != nil {
		return err
	}
	return e.enqueue(ctx, inc.ID, "opened", now)
}

func (e *Engine) resolve(ctx context.Context, rule *store.AlertRule, node *store.Node, value float64, now int64) error {
	inc, err := e.store.ActiveIncident(ctx, rule.ID, node.ID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		return err
	}
	resolved, err := e.store.ResolveIncident(ctx, inc.ID, now)
	if err != nil {
		return err
	}
	if !resolved {
		return nil
	}
	e.log.Info("incident resolved", "rule", rule.Name, "node", node.Name,
		"value", value)
	if err := e.store.AddIncidentEvent(ctx, inc.ID, "resolved", "",
		fmt.Sprintf("recovered at %s", formatValue(rule.Metric, value)), now); err != nil {
		return err
	}
	return e.enqueue(ctx, inc.ID, "resolved", now)
}

func (e *Engine) enqueue(ctx context.Context, incidentID, event string, now int64) error {
	channels, err := e.store.EnabledChannels(ctx)
	if err != nil {
		return err
	}
	for _, ch := range channels {
		if _, err := e.store.EnqueueNotification(ctx, incidentID, ch.ID, event, now); err != nil {
			return err
		}
	}
	return nil
}

func incidentTitle(rule *store.AlertRule, node *store.Node) string {
	if rule.Metric == MetricNodeOffline {
		return fmt.Sprintf("%s is offline", node.Name)
	}
	return fmt.Sprintf("%s %s %s on %s", metricLabel(rule.Metric), operatorWord(rule.Operator), formatValue(rule.Metric, rule.Threshold), node.Name)
}

func metricLabel(metric string) string {
	switch metric {
	case MetricCPU:
		return "CPU"
	case MetricLoad1:
		return "load1"
	case MetricLoad5:
		return "load5"
	case MetricLoad15:
		return "load15"
	case MetricMem:
		return "memory"
	case MetricSwap:
		return "swap"
	case MetricDisk:
		return "disk usage"
	case MetricNetRx:
		return "network receive"
	case MetricNetTx:
		return "network transmit"
	case MetricDiskRead:
		return "disk read"
	case MetricDiskWrite:
		return "disk write"
	case MetricReadIOPS:
		return "disk read IOPS"
	case MetricWriteIOPS:
		return "disk write IOPS"
	default:
		return metric
	}
}

func operatorWord(op string) string {
	switch op {
	case OpGT, OpGTE:
		return "above"
	case OpLT, OpLTE:
		return "below"
	case OpEQ:
		return "equal to"
	case OpNEQ:
		return "not equal to"
	default:
		return op
	}
}

// formatValue renders a metric value with a useful unit.
func formatValue(metric string, v float64) string {
	switch metric {
	case MetricCPU, MetricMem, MetricSwap, MetricDisk:
		return fmt.Sprintf("%.1f%%", v)
	case MetricNetRx, MetricNetTx, MetricDiskRead, MetricDiskWrite:
		return humanBytes(v) + "/s"
	case MetricLoad1, MetricLoad5, MetricLoad15:
		return fmt.Sprintf("%.2f", v)
	default:
		if math.Abs(v) >= 1000 {
			return fmt.Sprintf("%.0f", v)
		}
		return trimFloat(v)
	}
}

func trimFloat(v float64) string {
	return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.2f", v), "0"), ".")
}

func humanBytes(v float64) string {
	const unit = 1024
	if v < unit {
		return fmt.Sprintf("%.0f B", v)
	}
	units := []string{"KiB", "MiB", "GiB", "TiB", "PiB"}
	i := -1
	for v >= unit && i < len(units)-1 {
		v /= unit
		i++
	}
	return fmt.Sprintf("%.1f %s", v, units[i])
}

// QuietHours returns true when local time falls in the configured window.
func (e *Engine) inQuietHours(t time.Time) bool {
	if e.opts.QuietHours == "" {
		return false
	}
	start, end, err := config.ParseClockWindow(e.opts.QuietHours)
	if err != nil {
		return false
	}
	day := time.Duration(t.Hour())*time.Hour + time.Duration(t.Minute())*time.Minute
	return config.InWindow(day, start, end)
}
