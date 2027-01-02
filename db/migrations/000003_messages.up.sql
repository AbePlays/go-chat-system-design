CREATE TABLE messages (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    conversation_id UUID NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
    sender_id UUID NOT NULL REFERENCES profiles(user_id),
    client_message_id UUID NOT NULL,
    body TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT message_body_length CHECK (
        char_length(body) BETWEEN 1 AND 4000
    ),
    CONSTRAINT message_client_id_unique UNIQUE (sender_id, client_message_id)
);

CREATE INDEX messages_by_conversation_time
    ON messages (conversation_id, created_at DESC, id DESC);

ALTER TABLE conversation_members
    ADD COLUMN last_read_message_id UUID;

ALTER TABLE conversation_members
    ADD CONSTRAINT conversation_members_last_read_message_fk
    FOREIGN KEY (last_read_message_id) REFERENCES messages(id);
