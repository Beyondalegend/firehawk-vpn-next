# ========================================================
# Stage: Frontend (Vite)
# ========================================================
FROM --platform=$BUILDPLATFORM node:26-alpine AS frontend
WORKDIR /src/frontend
COPY frontend/package.json frontend/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY frontend/ ./
COPY internal/web/translation /src/internal/web/translation
RUN npm run build

# ========================================================
# Stage: Builder
# ========================================================
FROM golang:1.27-alpine AS builder
WORKDIR /app
ARG TARGETARCH
ARG TARGETVARIANT
ARG BUILD_COMMIT=dev
ARG BUILD_DATE=unknown

RUN apk --no-cache --update add \
  build-base \
  gcc \
  curl \
  unzip

COPY . .
COPY --from=frontend /src/internal/web/dist ./internal/web/dist

ENV CGO_ENABLED=1
ENV CGO_CFLAGS="-D_LARGEFILE64_SOURCE"
RUN go build -trimpath -ldflags "-w -s -X github.com/mhsanaei/3x-ui/v3/internal/config.buildCommit=${BUILD_COMMIT} -X github.com/mhsanaei/3x-ui/v3/internal/config.buildDate=${BUILD_DATE}" -o build/firehawk-vpn .
RUN sh ./DockerInit.sh "$TARGETARCH" "$TARGETVARIANT"

# ========================================================
# Stage: Final Image (Firehawk VPN Next — non-root)
# ========================================================
FROM alpine:3.21
ENV TZ=UTC
WORKDIR /opt/firehawk-vpn

RUN apk add --no-cache --update \
  ca-certificates \
  tzdata \
  bash \
  curl \
  openssl \
  && addgroup -S firehawk \
  && adduser -S -D -H -G firehawk -h /var/lib/firehawk-vpn -s /sbin/nologin firehawk \
  && mkdir -p /opt/firehawk-vpn/bin /etc/firehawk-vpn/certs /var/lib/firehawk-vpn /var/log/firehawk-vpn /run/firehawk-vpn \
  && chown -R firehawk:firehawk /opt/firehawk-vpn/bin /var/lib/firehawk-vpn /var/log/firehawk-vpn /run/firehawk-vpn \
  && chown -R root:firehawk /etc/firehawk-vpn \
  && chmod 0750 /etc/firehawk-vpn /etc/firehawk-vpn/certs /var/lib/firehawk-vpn /var/log/firehawk-vpn /run/firehawk-vpn

COPY --from=builder /app/build/ /opt/firehawk-vpn/
COPY --from=builder /app/DockerEntrypoint.sh /opt/firehawk-vpn/DockerEntrypoint.sh
COPY --from=builder /app/deploy/firehawk-vpn-cli.sh /usr/local/bin/firehawk-vpn-cli
COPY --from=builder /app/internal/web/translation /opt/firehawk-vpn/internal/web/translation

RUN chmod 0755 /opt/firehawk-vpn/firehawk-vpn /opt/firehawk-vpn/DockerEntrypoint.sh /usr/local/bin/firehawk-vpn-cli \
  && chown -R firehawk:firehawk /opt/firehawk-vpn/bin

ENV FIREHAWK_APP_FOLDER="/opt/firehawk-vpn"
ENV FIREHAWK_CONFIG_FOLDER="/etc/firehawk-vpn"
ENV FIREHAWK_DB_FOLDER="/var/lib/firehawk-vpn"
ENV FIREHAWK_LOG_FOLDER="/var/log/firehawk-vpn"
ENV FIREHAWK_RUNTIME_FOLDER="/run/firehawk-vpn"
ENV FIREHAWK_BIN_FOLDER="/opt/firehawk-vpn/bin"
ENV FIREHAWK_ENABLE_FAIL2BAN="false"
ENV FIREHAWK_DB_TYPE="sqlite"
ENV FIREHAWK_DB_DSN=""

USER firehawk:firehawk
EXPOSE 2053
VOLUME ["/var/lib/firehawk-vpn", "/etc/firehawk-vpn"]
CMD ["/opt/firehawk-vpn/firehawk-vpn", "run"]
ENTRYPOINT ["/opt/firehawk-vpn/DockerEntrypoint.sh"]
