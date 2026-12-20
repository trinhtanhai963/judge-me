CREATE TABLE misc_configs (
    id SERIAL PRIMARY KEY,
    key VARCHAR(256) UNIQUE NOT NULL,
    value TEXT
);

CREATE TABLE navigation_bars (
    id SERIAL PRIMARY KEY,
    "order" INTEGER DEFAULT 0,
    key VARCHAR(10) UNIQUE,
    label VARCHAR(20),
    path VARCHAR(256) DEFAULT '#',
    regex VARCHAR(200) DEFAULT '',
    parent_id INTEGER REFERENCES navigation_bars(id) ON DELETE CASCADE
);

CREATE TABLE badges (
    id SERIAL PRIMARY KEY,
    name VARCHAR(128) UNIQUE NOT NULL,
    mini VARCHAR(256),
    full_size VARCHAR(256)
);

CREATE TABLE user_badges (
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    badge_id INTEGER NOT NULL REFERENCES badges(id) ON DELETE CASCADE,
    PRIMARY KEY(user_id, badge_id)
);

ALTER TABLE judge_problems ADD CONSTRAINT fk_judge_problems_problem FOREIGN KEY (problem_id) REFERENCES problems(id) ON DELETE CASCADE;
