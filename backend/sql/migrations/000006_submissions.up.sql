CREATE TABLE submissions (
    id SERIAL PRIMARY KEY,
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    problem_id INTEGER NOT NULL REFERENCES problems(id) ON DELETE CASCADE,
    language_id INTEGER NOT NULL REFERENCES languages(id),
    date TIMESTAMPTZ DEFAULT NOW(),
    time DOUBLE PRECISION,
    memory DOUBLE PRECISION,
    points DOUBLE PRECISION,
    case_points DOUBLE PRECISION DEFAULT 0,
    case_total DOUBLE PRECISION DEFAULT 0,
    status VARCHAR(2) DEFAULT 'QU' NOT NULL,
    result VARCHAR(3),
    error TEXT,
    current_testcase INTEGER DEFAULT 0,
    batch BOOLEAN DEFAULT FALSE,
    judged_on_id INTEGER REFERENCES judges(id) ON DELETE SET NULL,
    judged_date TIMESTAMPTZ,
    rejudged_date TIMESTAMPTZ,
    is_pretested BOOLEAN DEFAULT FALSE,
    contest_object_id INTEGER, -- FK added later
    locked_after TIMESTAMPTZ
);

CREATE TABLE submission_sources (
    id SERIAL PRIMARY KEY,
    submission_id INTEGER UNIQUE NOT NULL REFERENCES submissions(id) ON DELETE CASCADE,
    source TEXT NOT NULL
);

CREATE TABLE submission_test_cases (
    id SERIAL PRIMARY KEY,
    submission_id INTEGER NOT NULL REFERENCES submissions(id) ON DELETE CASCADE,
    "case" INTEGER NOT NULL,
    status VARCHAR(3) NOT NULL,
    time DOUBLE PRECISION,
    memory DOUBLE PRECISION,
    points DOUBLE PRECISION,
    total DOUBLE PRECISION,
    batch INTEGER,
    feedback VARCHAR(50) DEFAULT '',
    extended_feedback TEXT DEFAULT '',
    output TEXT DEFAULT '',
    UNIQUE(submission_id, "case")
);

CREATE INDEX idx_sub_problem_user_points_time ON submissions(problem_id, user_id, points DESC, time ASC);
CREATE INDEX idx_sub_contest_problem_user ON submissions(contest_object_id, problem_id, user_id, points DESC, time ASC);
CREATE INDEX idx_sub_result_id ON submissions(result, id DESC);
CREATE INDEX idx_sub_result_lang_id ON submissions(result, language_id, id DESC);
CREATE INDEX idx_sub_lang_id ON submissions(language_id, id DESC);
CREATE INDEX idx_sub_result_problem ON submissions(result, problem_id);
CREATE INDEX idx_sub_lang_problem_result ON submissions(language_id, problem_id, result);
CREATE INDEX idx_sub_problem_result ON submissions(problem_id, result);
CREATE INDEX idx_sub_user_problem_result ON submissions(user_id, problem_id, result);
CREATE INDEX idx_sub_user_result ON submissions(user_id, result);
CREATE INDEX idx_sub_user_id ON submissions(user_id, id DESC);
CREATE INDEX idx_sub_user_date ON submissions(user_id, date);
CREATE INDEX idx_sub_problem_date ON submissions(problem_id, date DESC);
CREATE INDEX idx_sub_status ON submissions(status);
