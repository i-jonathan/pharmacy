FROM golang:1.25-alpine AS builder

RUN apk add --no-cache git

WORKDIR /app

COPY backend/go.mod backend/go.sum ./
RUN go mod download

COPY backend/ .

RUN go build -o main .

FROM alpine:latest

# pg_dump/pg_restore for the daily backups (T-026): they must be at least the database server's
# version: 18, as compose.yml's postgres and CI. Upgrade them together.
# Backups go to /backups, beside /main; mount a volume there to keep them outside the container.
# tzdata lets TZ (set in compose.yml) give the shop's day: the backup day and file names, and the
# 03:00 session end, follow it; without it the container runs on UTC.
RUN apk add --no-cache postgresql18-client tzdata \
    && adduser -D appuser \
    && mkdir /app /backups \
    && chown -R appuser:appuser /app /backups \
    && chmod 700 /backups

WORKDIR /

COPY --from=builder /app/main /main

USER appuser

ENTRYPOINT ["/main"]
