-- M2: learners stop, start and reboot instances. stop_requested is the
-- desired power state; reboot_requested is a one-shot request the reconciler
-- clears once it observes the instance running again at that generation.
ALTER TABLE instances ADD COLUMN stop_requested INTEGER NOT NULL DEFAULT 0
    CHECK (stop_requested IN (0, 1));
ALTER TABLE instances ADD COLUMN reboot_requested INTEGER NOT NULL DEFAULT 0
    CHECK (reboot_requested IN (0, 1));
INSERT INTO schema_migrations(version, applied_at) VALUES (7, unixepoch());
