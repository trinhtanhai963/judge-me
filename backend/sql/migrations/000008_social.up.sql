CREATE TABLE comments (
    id SERIAL PRIMARY KEY,
    author_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    time TIMESTAMPTZ DEFAULT NOW(),
    page VARCHAR(30) NOT NULL,
    score INTEGER DEFAULT 0,
    body TEXT NOT NULL,
    hidden BOOLEAN DEFAULT FALSE,
    parent_id INTEGER REFERENCES comments(id) ON DELETE SET NULL
);

CREATE TABLE comment_votes (
    id SERIAL PRIMARY KEY,
    voter_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    comment_id INTEGER NOT NULL REFERENCES comments(id) ON DELETE CASCADE,
    score INTEGER NOT NULL,
    UNIQUE(voter_id, comment_id)
);

CREATE TABLE comment_locks (
    id SERIAL PRIMARY KEY,
    page VARCHAR(30) UNIQUE NOT NULL,
    locked_at TIMESTAMPTZ DEFAULT NOW()
);

CREATE TABLE blog_posts (
    id SERIAL PRIMARY KEY,
    title VARCHAR(200) NOT NULL,
    slug VARCHAR(200),
    content TEXT NOT NULL,
    publish_on TIMESTAMPTZ NOT NULL,
    is_visible BOOLEAN DEFAULT FALSE,
    og_image VARCHAR(150),
    summary TEXT DEFAULT '',
    author_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    organization_id INTEGER REFERENCES organizations(id) ON DELETE SET NULL,
    created_at TIMESTAMPTZ DEFAULT NOW(),
    updated_at TIMESTAMPTZ DEFAULT NOW()
);

CREATE TABLE blog_votes (
    id SERIAL PRIMARY KEY,
    voter_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    post_id INTEGER NOT NULL REFERENCES blog_posts(id) ON DELETE CASCADE,
    score INTEGER NOT NULL,
    UNIQUE(voter_id, post_id)
);

CREATE TABLE notifications (
    id SERIAL PRIMARY KEY,
    owner_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    author_id INTEGER REFERENCES users(id) ON DELETE SET NULL,
    category VARCHAR(10) NOT NULL,
    html_link TEXT DEFAULT '',
    body TEXT DEFAULT '',
    time TIMESTAMPTZ DEFAULT NOW(),
    read BOOLEAN DEFAULT FALSE
);

CREATE TABLE tickets (
    id SERIAL PRIMARY KEY,
    title VARCHAR(200) NOT NULL,
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    time TIMESTAMPTZ DEFAULT NOW(),
    content_type VARCHAR(50),
    object_id INTEGER,
    is_open BOOLEAN DEFAULT TRUE,
    linked_item TEXT
);

CREATE TABLE ticket_messages (
    id SERIAL PRIMARY KEY,
    ticket_id INTEGER NOT NULL REFERENCES tickets(id) ON DELETE CASCADE,
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    body TEXT NOT NULL,
    time TIMESTAMPTZ DEFAULT NOW()
);

CREATE TABLE ticket_assignees (
    ticket_id INTEGER NOT NULL REFERENCES tickets(id) ON DELETE CASCADE,
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    PRIMARY KEY(ticket_id, user_id)
);
