-- +goose Up
-- The Auth service owns this table. Its goose version table is auth_goose_db_version,
-- so it does not clash with Ledger migrations in the same database.
CREATE TABLE users (
    id            BIGSERIAL PRIMARY KEY,
    email         TEXT        NOT NULL,
    password_hash TEXT        NOT NULL,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT users_email_key UNIQUE (email),
    CONSTRAINT users_email_lower CHECK (email = lower(email))
);

-- +goose Down
DROP TABLE users;
