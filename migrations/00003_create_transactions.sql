-- +goose Up
CREATE TABLE transactions (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id UUID NOT NULL REFERENCES users (id),
    amount_minor BIGINT NOT NULL CHECK (amount_minor > 0),
    category VARCHAR(100) NOT NULL CHECK (category <> '' AND category = lower(btrim(category))),
    description VARCHAR(1000) NOT NULL DEFAULT '',
    date DATE NOT NULL CHECK (date BETWEEN DATE '0001-01-01' AND DATE '9999-12-31'),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX transactions_user_date_idx ON transactions (user_id, date);
CREATE INDEX transactions_user_category_date_idx ON transactions (user_id, category, date);

-- +goose Down
DROP TABLE transactions;
