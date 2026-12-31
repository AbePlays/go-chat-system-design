FROM golang:1.27.5-alpine AS builder
WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 go build -o /chat-server

FROM alpine:3.22
RUN apk add --no-cache ca-certificates
WORKDIR /app

COPY --from=builder /chat-server /app/chat-server
EXPOSE 8080
CMD ["/app/chat-server"]
