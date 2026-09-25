CREATE TABLE users (
    id UUID PRIMARY KEY,
    email TEXT NOT NULL,
    password_hash TEXT NOT NULL,
    display_name TEXT NOT NULL,
    role TEXT NOT NULL CHECK (role IN ('participant', 'organizer', 'admin')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (email = lower(email))
);
CREATE UNIQUE INDEX users_email_unique ON users (email);

CREATE TABLE contests (
    id UUID PRIMARY KEY,
    organizer_id UUID NOT NULL REFERENCES users(id),
    title TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    starts_at TIMESTAMPTZ NOT NULL,
    ends_at TIMESTAMPTZ NOT NULL,
    status TEXT NOT NULL DEFAULT 'draft' CHECK (status IN ('draft', 'published')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (ends_at > starts_at)
);
CREATE INDEX contests_window_idx ON contests (starts_at, ends_at);

CREATE TABLE problems (
    id UUID PRIMARY KEY,
    contest_id UUID NOT NULL REFERENCES contests(id) ON DELETE CASCADE,
    slug TEXT NOT NULL,
    title TEXT NOT NULL,
    statement TEXT NOT NULL DEFAULT '',
    position INTEGER NOT NULL CHECK (position > 0),
    time_limit_ms INTEGER NOT NULL CHECK (time_limit_ms BETWEEN 1 AND 10000),
    memory_limit_mb BIGINT NOT NULL CHECK (memory_limit_mb BETWEEN 16 AND 1024),
    output_limit_kb BIGINT NOT NULL CHECK (output_limit_kb BETWEEN 1 AND 1024),
    checker_type TEXT NOT NULL DEFAULT 'token' CHECK (checker_type IN ('token', 'exact')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (contest_id, slug),
    UNIQUE (contest_id, position)
);

CREATE TABLE test_cases (
    id UUID PRIMARY KEY,
    problem_id UUID NOT NULL REFERENCES problems(id) ON DELETE CASCADE,
    position INTEGER NOT NULL CHECK (position > 0),
    is_sample BOOLEAN NOT NULL DEFAULT false,
    points INTEGER NOT NULL DEFAULT 0 CHECK (points >= 0),
    input_key TEXT NOT NULL UNIQUE,
    output_key TEXT NOT NULL UNIQUE,
    input_size BIGINT NOT NULL CHECK (input_size >= 0),
    output_size BIGINT NOT NULL CHECK (output_size >= 0),
    input_sha256 CHAR(64) NOT NULL CHECK (input_sha256 ~ '^[0-9a-f]{64}$'),
    output_sha256 CHAR(64) NOT NULL CHECK (output_sha256 ~ '^[0-9a-f]{64}$'),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (problem_id, position)
);
CREATE INDEX test_cases_problem_order_idx ON test_cases (problem_id, position);

CREATE TABLE submissions (
    id UUID PRIMARY KEY,
    user_id UUID NOT NULL REFERENCES users(id),
    problem_id UUID NOT NULL REFERENCES problems(id),
    language TEXT NOT NULL CHECK (language IN ('go', 'cpp', 'python')),
    source_code BYTEA NOT NULL CHECK (octet_length(source_code) BETWEEN 1 AND 1048576),
    state TEXT NOT NULL DEFAULT 'queued' CHECK (state IN ('queued', 'processing', 'finished', 'failed')),
    verdict TEXT CHECK (verdict IN ('AC', 'WA', 'TLE', 'MLE', 'OLE', 'RE', 'CE', 'SystemError')),
    execution_time_ms BIGINT CHECK (execution_time_ms >= 0),
    memory_used_kb BIGINT CHECK (memory_used_kb >= 0),
    failed_test INTEGER CHECK (failed_test > 0),
    compiler_output TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    started_at TIMESTAMPTZ,
    finished_at TIMESTAMPTZ,
    CHECK ((state IN ('queued', 'processing') AND finished_at IS NULL)
        OR (state IN ('finished', 'failed') AND finished_at IS NOT NULL))
);
CREATE INDEX submissions_user_created_idx ON submissions (user_id, created_at DESC);
CREATE INDEX submissions_problem_created_idx ON submissions (problem_id, created_at DESC);
CREATE INDEX submissions_state_created_idx ON submissions (state, created_at);
