# syntax=docker/dockerfile:1

FROM golang:1.25.3-alpine AS builder

RUN apk add --no-cache ca-certificates

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY cmd ./cmd
COPY internal ./internal

RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/ks-wholesale-api ./cmd/server \
    && mkdir -p /out/uploads \
    && chmod 0750 /out/uploads

FROM gcr.io/distroless/static-debian12:nonroot

WORKDIR /app

COPY --from=builder /out/ks-wholesale-api /app/ks-wholesale-api
COPY --from=builder --chown=65532:65532 /out/uploads /app/uploads

ENV PORT=8080 \
    APP_ENV=production \
    STORE_TYPE=postgres \
    CORS_ORIGIN=https://ks-wholesale-app.kannan-a0224.workers.dev \
    UPLOAD_DIR=/app/uploads

USER 65532:65532

EXPOSE 8080

ENTRYPOINT ["/app/ks-wholesale-api"]
