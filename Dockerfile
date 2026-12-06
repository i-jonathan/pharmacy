FROM golang:1.25-alpine AS builder

RUN apk add --no-cache git

WORKDIR /app

COPY backend/go.mod backend/go.sum ./
RUN go mod download

COPY backend/ .

RUN go build -o main .

FROM alpine:latest

# pg_dump/pg_restore for the daily backups (T-026): they must be at least the database server's
# version. 18 matches CI; compose.yml's postgres:latest should be pinned to 18 to match (T-159).
# Backups go to /backups, beside /main; mount a volume there to keep them outside the container.
RUN apk add --no-cache postgresql18-client \
    && adduser -D appuser \
    && mkdir /app /backups \
    && chown -R appuser:appuser /app /backups

WORKDIR /

COPY --from=builder /app/main /main

USER appuser

ENTRYPOINT ["/main"]
