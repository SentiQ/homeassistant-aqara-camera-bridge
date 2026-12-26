FROM golang:1.26-alpine AS build
WORKDIR /src
COPY src/go.mod src/go.sum ./
RUN go mod download
COPY src/ ./
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /aqara-g4 .

FROM alpine:3.23
RUN apk add --no-cache ca-certificates ffmpeg tini
RUN set -eu; \
    case "$(uname -m)" in \
      x86_64) f=amd64; sum=1929e3f41bbb9dae76e0180a25271f019c66e291aef316e225fd044fbb51686c ;; \
      aarch64) f=arm64; sum=876cb62cd9140e8bb21db02b4539d44aed5b565bc24996cb94f8b9e87ea035f0 ;; \
      *) echo "unsupported architecture"; exit 1 ;; \
    esac; \
    wget -qO /usr/local/bin/go2rtc "https://github.com/AlexxIT/go2rtc/releases/download/v1.11.0/go2rtc_linux_$f"; \
    echo "$sum  /usr/local/bin/go2rtc" | sha256sum -c; \
    chmod +x /usr/local/bin/go2rtc
COPY --from=build /aqara-g4 /usr/local/bin/aqara-g4
LABEL io.hass.type="app" io.hass.version="0.5.1" io.hass.arch="aarch64|amd64"
ENTRYPOINT ["/sbin/tini", "--", "/usr/local/bin/aqara-g4", "serve"]
