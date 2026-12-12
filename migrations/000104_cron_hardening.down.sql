DROP TABLE IF EXISTS cron_occurrences;

ALTER TABLE cron_jobs
    DROP COLUMN IF EXISTS precheck_cursor,
    DROP COLUMN IF EXISTS precheck_config,
    DROP COLUMN IF EXISTS consecutive_errors,
    DROP COLUMN IF EXISTS max_daily_runs,
    DROP COLUMN IF EXISTS max_run_duration_seconds;
