-- +goose Up
-- Data now belongs to a user (id comes from the Auth service). Rows created before
-- authentication existed stay with user_id = 0.
ALTER TABLE budgets ADD COLUMN user_id BIGINT NOT NULL DEFAULT 0;
ALTER TABLE budgets DROP CONSTRAINT budgets_category_key;
ALTER TABLE budgets ADD CONSTRAINT budgets_user_category_key UNIQUE (user_id, category);

ALTER TABLE expenses ADD COLUMN user_id BIGINT NOT NULL DEFAULT 0;
DROP INDEX expenses_category_date_idx;
CREATE INDEX expenses_user_category_date_idx ON expenses(user_id, category, date);

-- +goose Down
-- Fails if two users have a budget for the same category (the old schema cannot store it).
DROP INDEX expenses_user_category_date_idx;
CREATE INDEX expenses_category_date_idx ON expenses(category, date);
ALTER TABLE expenses DROP COLUMN user_id;

ALTER TABLE budgets DROP CONSTRAINT budgets_user_category_key;
ALTER TABLE budgets ADD CONSTRAINT budgets_category_key UNIQUE (category);
ALTER TABLE budgets DROP COLUMN user_id;
