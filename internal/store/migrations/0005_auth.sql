-- 0005_auth: dashboard authentication and one-time enrollment state.
--
-- Sessions carry the synchronizer token used for CSRF checks. Passwords are
-- argon2id PHC strings (see internal/auth/password.go); the schema already
-- reserves the password_hash column. TOTP replay protection needs the last
-- accepted time step.

ALTER TABLE sessions ADD COLUMN csrf_token TEXT NOT NULL DEFAULT '';

ALTER TABLE users ADD COLUMN totp_last_used INTEGER NOT NULL DEFAULT 0;
ALTER TABLE users ADD COLUMN password_changed_at INTEGER;

CREATE INDEX IF NOT EXISTS idx_audit_action ON audit_log(action);
CREATE INDEX IF NOT EXISTS idx_audit_actor ON audit_log(actor);
