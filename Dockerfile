# syntax=docker/dockerfile:1
FROM node:22-bookworm-slim AS web

WORKDIR /src/web/admin
COPY web/admin/package.json web/admin/package-lock.json ./
RUN npm ci
COPY web/admin/ ./
RUN npm run build

FROM golang:1.25-bookworm AS build

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/internal/web/static ./internal/web/static
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/yice ./cmd/yice \
    && mkdir -p /out/data && chown 65532:65532 /out/data

FROM gcr.io/distroless/static-debian12:nonroot

COPY --from=build --chown=65532:65532 /out/yice /usr/local/bin/yice
COPY --from=build --chown=65532:65532 /out/data /data

ENV YICE_DATA_DIR=/data
VOLUME ["/data"]
EXPOSE 8080

USER 65532:65532
ENTRYPOINT ["/usr/local/bin/yice"]
CMD ["serve", "--addr", ":8080", "--data-dir", "/data"]
