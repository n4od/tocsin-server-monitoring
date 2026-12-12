# syntax=docker/dockerfile:1

FROM node:22-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

FROM golang:1.27-alpine AS build
WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .
# Use the dashboard built from source rather than the committed snapshot.
COPY --from=web /src/internal/web/dist ./internal/web/dist

ARG VERSION=dev
ARG COMMIT=none
ARG BUILD_DATE=unknown

RUN CGO_ENABLED=0 GOOS=linux go build -trimpath \
    -ldflags "-s -w \
      -X github.com/n4od/tocsin-server-monitoring/internal/version.Version=${VERSION} \
      -X github.com/n4od/tocsin-server-monitoring/internal/version.Commit=${COMMIT} \
      -X github.com/n4od/tocsin-server-monitoring/internal/version.BuildDate=${BUILD_DATE}" \
    -o /out/tocsin ./cmd/tocsin

# Prepare a data directory owned by the distroless nonroot user (65532).
RUN mkdir -p /out/data && touch /out/data/.keep && chown -R 65532:65532 /out/data

FROM gcr.io/distroless/static-debian12:nonroot

COPY --from=build /out/tocsin /usr/local/bin/tocsin
COPY --from=build --chown=65532:65532 /out/data/ /var/lib/tocsin/
COPY --chown=65532:65532 deploy/docker/config.yaml /etc/tocsin/config.yaml

USER 65532:65532
EXPOSE 8080
VOLUME ["/var/lib/tocsin"]

ENTRYPOINT ["/usr/local/bin/tocsin"]
CMD ["all-in-one", "--config", "/etc/tocsin/config.yaml"]
