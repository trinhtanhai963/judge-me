CREATE TABLE problem_data (
    id SERIAL PRIMARY KEY,
    problem_id INTEGER UNIQUE REFERENCES problems(id) ON DELETE CASCADE,
    zipfile VARCHAR(256),
    generator VARCHAR(256),
    output_prefix INTEGER,
    output_limit INTEGER,
    feedback VARCHAR(50) DEFAULT '',
    grader VARCHAR(30) DEFAULT 'standard',
    grader_args TEXT,
    checker VARCHAR(30) DEFAULT 'standard',
    checker_args TEXT,
    custom_checker TEXT,
    custom_validator TEXT,
    interactive_judge TEXT,
    unicode BOOLEAN DEFAULT FALSE,
    nobigmath BOOLEAN DEFAULT FALSE,
    "precision" INTEGER DEFAULT 6
);

CREATE TABLE problem_test_cases (
    id SERIAL PRIMARY KEY,
    problem_data_id INTEGER NOT NULL REFERENCES problem_data(id) ON DELETE CASCADE,
    "order" INTEGER NOT NULL,
    type VARCHAR(10) DEFAULT 'normal',
    input_file VARCHAR(256),
    output_file VARCHAR(256),
    points DOUBLE PRECISION DEFAULT 0,
    is_pretest BOOLEAN DEFAULT FALSE,
    output_prefix INTEGER,
    output_limit INTEGER,
    checker VARCHAR(30),
    checker_args TEXT,
    generator_args TEXT
);
