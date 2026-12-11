FROM golang:1.27.0-alpine AS build

WORKDIR /src
ENV GOTOOLCHAIN=local CGO_ENABLED=0

COPY mobility_backend_go/go.mod mobility_backend_go/go.sum ./
RUN go mod download

COPY mobility_backend_go/ ./
RUN go build -mod=readonly -buildvcs=false -trimpath -o /out/mobility-backend-go .

FROM alpine:3.24 AS runtime

WORKDIR /app
COPY --from=build /out/mobility-backend-go /usr/local/bin/mobility-backend-go
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
RUN mkdir -p storage/app/private storage/app/public storage/framework/sessions storage/logs \
    && chown -R 65532:65532 storage

ENV APP_ENV=production \
    APP_URL=http://127.0.0.1:8000 \
    SERVER_HOST=0.0.0.0 \
    SERVER_PORT=8000 \
    SERVER_SHUTDOWN_TIMEOUT=10 \
    SESSION_DRIVER=memory \
    CACHE_STORE=memory \
    QUEUE_CONNECTION=sync

USER 65532:65532
EXPOSE 8000
STOPSIGNAL SIGTERM
HEALTHCHECK --interval=10s --timeout=3s --start-period=5s --retries=3 \
    CMD wget -q -T 2 -O /dev/null "http://127.0.0.1:${SERVER_PORT}/up" || exit 1

ENTRYPOINT ["/usr/local/bin/mobility-backend-go"]
