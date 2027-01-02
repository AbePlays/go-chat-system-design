ALTER TABLE conversation_members
    DROP CONSTRAINT IF EXISTS conversation_members_last_read_message_fk;

ALTER TABLE conversation_members
    DROP COLUMN IF EXISTS last_read_message_id;

DROP TABLE IF EXISTS messages;
