FROM golang:1.27.5-alpine AS builder
WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download
RUN CGO_ENABLED=0 go install -tags 'postgres' github.com/golang-migrate/migrate/v4/cmd/migrate@v4.20.1

COPY . .
RUN CGO_ENABLED=0 go build -o /chat-server

FROM alpine:3.22
RUN apk add --no-cache ca-certificates
WORKDIR /app
COPY --from=builder /go/bin/migrate /app/migrate
COPY db/migrations /app/db/migrations

COPY --from=builder /chat-server /app/chat-server
EXPOSE 8080
COPY entrypoint.sh /app/entrypoint.sh
RUN chmod +x /app/entrypoint.sh
ENTRYPOINT ["/app/entrypoint.sh"]
