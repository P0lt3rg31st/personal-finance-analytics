-- +goose Up
CREATE TABLE budgets (
    user_id UUID NOT NULL REFERENCES users (id),
    category VARCHAR(100) NOT NULL CHECK (category <> '' AND category = lower(btrim(category))),
    limit_minor BIGINT NOT NULL CHECK (limit_minor > 0),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, category)
);

-- +goose Down
DROP TABLE budgets;
