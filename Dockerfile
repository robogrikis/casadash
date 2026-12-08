# ---- frontend ----
FROM node:22-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build   # outputs to /src/internal/webui/dist

# ---- backend ----
FROM golang:1.27-alpine AS go
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
COPY --from=web /src/internal/webui/dist ./internal/webui/dist
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /casadash ./cmd/casadash

# ---- runtime ----
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=go /casadash /casadash
COPY LICENSE /LICENSE
LABEL org.opencontainers.image.title="CasaDash" \
      org.opencontainers.image.source="https://github.com/robogrikis/casadash" \
      org.opencontainers.image.licenses="AGPL-3.0-or-later"
ENV CASADASH_ADDR=:3000 CASADASH_DATA=/data
VOLUME /data
EXPOSE 3000
USER nonroot:nonroot
ENTRYPOINT ["/casadash"]
