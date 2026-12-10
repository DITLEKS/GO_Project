-- +goose Up
-- Version of the data behind a user's reports. It is part of the Redis key, so a cached
-- report stops being used as soon as the write is committed, even if Redis was down at
-- that moment. Triggers change it in the same transaction as the data.
CREATE TABLE report_versions (
    user_id BIGINT PRIMARY KEY,
    version BIGINT NOT NULL
);

INSERT INTO report_versions (user_id, version)
SELECT user_id, 1 FROM (SELECT user_id FROM budgets UNION SELECT user_id FROM expenses) AS known;

-- +goose StatementBegin
CREATE FUNCTION bump_report_version() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'TRUNCATE' THEN
        UPDATE report_versions SET version = version + 1;
        RETURN NULL;
    END IF;
    IF TG_OP IN ('INSERT', 'UPDATE') THEN
        INSERT INTO report_versions (user_id, version) VALUES (NEW.user_id, 1)
        ON CONFLICT (user_id) DO UPDATE SET version = report_versions.version + 1;
    END IF;
    IF TG_OP = 'DELETE' THEN
        INSERT INTO report_versions (user_id, version) VALUES (OLD.user_id, 1)
        ON CONFLICT (user_id) DO UPDATE SET version = report_versions.version + 1;
    ELSIF TG_OP = 'UPDATE' AND OLD.user_id <> NEW.user_id THEN
        UPDATE report_versions SET version = version + 1 WHERE user_id = OLD.user_id;
    END IF;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd

CREATE TRIGGER expenses_report_version AFTER INSERT OR UPDATE OR DELETE ON expenses
    FOR EACH ROW EXECUTE FUNCTION bump_report_version();
CREATE TRIGGER budgets_report_version AFTER INSERT OR UPDATE OR DELETE ON budgets
    FOR EACH ROW EXECUTE FUNCTION bump_report_version();
CREATE TRIGGER expenses_report_version_truncate AFTER TRUNCATE ON expenses
    FOR EACH STATEMENT EXECUTE FUNCTION bump_report_version();
CREATE TRIGGER budgets_report_version_truncate AFTER TRUNCATE ON budgets
    FOR EACH STATEMENT EXECUTE FUNCTION bump_report_version();

-- +goose Down
DROP TRIGGER budgets_report_version_truncate ON budgets;
DROP TRIGGER expenses_report_version_truncate ON expenses;
DROP TRIGGER budgets_report_version ON budgets;
DROP TRIGGER expenses_report_version ON expenses;
DROP FUNCTION bump_report_version();
DROP TABLE report_versions;
