CREATE TABLE profiles (
    user_id UUID PRIMARY KEY,
    username TEXT NOT NULL,
    username_normalized TEXT NOT NULL,
    display_name TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT profiles_username_length CHECK (
        char_length(username) BETWEEN 3 AND 32
    ),
    CONSTRAINT profiles_username_format CHECK (
        username_normalized ~ '^[a-z0-9_]+$'
    ),
    CONSTRAINT profiles_username_normalized_unique UNIQUE (username_normalized)
);
