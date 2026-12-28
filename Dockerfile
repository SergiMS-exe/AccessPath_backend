# ---- Build stage ----
FROM golang:1.26-alpine AS builder

WORKDIR /app

# Cache de capas
COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /app/bin/server ./cmd/server

# ---- Runtime stage ----
FROM alpine:3.21

# Certificados TLS para conexiones externas + usuario sin privilegios.
RUN apk --no-cache add ca-certificates \
    && addgroup -S -g 10001 app \
    && adduser -S -u 10001 -G app -H -h /app app

WORKDIR /app
COPY --from=builder --chown=app:app /app/bin/server .
COPY --from=builder --chown=app:app /app/config ./config

# Sin .env en la imagen: toda la configuracion llega en tiempo de ejecucion
# (environment / env_file de compose, secretos del orquestador...).
# Las migraciones y el seed van embebidos en el binario.
USER 10001:10001
EXPOSE 8080
CMD ["./server"]
