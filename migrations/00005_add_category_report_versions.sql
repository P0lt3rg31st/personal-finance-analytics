-- +goose Up
ALTER TABLE users RENAME COLUMN report_version TO report_version_base;

CREATE TABLE report_category_versions (
    user_id UUID NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    category VARCHAR(100) NOT NULL,
    version BIGINT NOT NULL CHECK (version > 0),
    PRIMARY KEY (user_id, category)
);

-- +goose Down
-- Fold committed category changes into the old counter so cached versions
-- stay valid across a rollback and a subsequent upgrade.
UPDATE users
SET report_version_base = report_version_base + category_versions.total
FROM (
    SELECT user_id, SUM(version) AS total
    FROM report_category_versions
    GROUP BY user_id
) AS category_versions
WHERE users.id = category_versions.user_id;

DROP TABLE report_category_versions;
ALTER TABLE users RENAME COLUMN report_version_base TO report_version;
