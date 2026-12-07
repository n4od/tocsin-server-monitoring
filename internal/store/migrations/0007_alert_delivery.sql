-- 0007_alert_delivery: rule targets and notification scheduling.
--
-- `target` narrows metrics that exist per device: a mount for disk metrics, an
-- interface for network metrics. An empty target means "worst of all devices".
-- `next_attempt_at` backs off failed deliveries without blocking other rows.

ALTER TABLE alert_rules ADD COLUMN target TEXT NOT NULL DEFAULT '';
ALTER TABLE notification_log ADD COLUMN next_attempt_at INTEGER NOT NULL DEFAULT 0;

CREATE INDEX IF NOT EXISTS idx_notification_due
    ON notification_log(status, next_attempt_at);
