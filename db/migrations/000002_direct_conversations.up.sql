CREATE TABLE conversations (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    type TEXT NOT NULL CHECK (type IN ('direct', 'group')),
    name TEXT,
    created_by UUID NOT NULL REFERENCES profiles(user_id),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT conversations_group_name CHECK (
        (type = 'direct' AND name IS NULL) OR
        (type = 'group' AND name IS NOT NULL AND char_length(name) BETWEEN 1 AND 80)
    )
);

CREATE TABLE direct_conversations (
    conversation_id UUID PRIMARY KEY REFERENCES conversations(id) ON DELETE CASCADE,
    user_low UUID NOT NULL REFERENCES profiles(user_id),
    user_high UUID NOT NULL REFERENCES profiles(user_id),
    CONSTRAINT direct_conversation_order CHECK (user_low < user_high),
    CONSTRAINT direct_conversation_pair_unique UNIQUE (user_low, user_high)
);

CREATE TABLE conversation_members (
    conversation_id UUID NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
    user_id UUID NOT NULL REFERENCES profiles(user_id),
    joined_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    left_at TIMESTAMPTZ,
    PRIMARY KEY (conversation_id, user_id),
    CONSTRAINT member_leave_after_join CHECK (left_at IS NULL OR left_at >= joined_at)
);

CREATE INDEX conversation_members_by_user
    ON conversation_members (user_id, conversation_id) WHERE left_at IS NULL;
