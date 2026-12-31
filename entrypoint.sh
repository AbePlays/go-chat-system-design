#!/bin/sh
set -eu

echo "running migrations..."
/app/migrate -path /app/db/migrations -database "$DATABASE_URL" up

exec /app/chat-server
