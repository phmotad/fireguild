# syntax=docker/dockerfile:1
FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
ARG TARGETOS TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags "-s -w -X github.com/phmotad/fireguild/internal/server.Version=${VERSION}" -o /out/fireguild ./cmd/fireguild

FROM alpine:3.22
LABEL org.opencontainers.image.title="FireGuild"
LABEL org.opencontainers.image.description="Self-hosted MCP hub for teams: shared skills, team memory and one endpoint for every agent"
LABEL org.opencontainers.image.source="https://github.com/phmotad/fireguild"
LABEL org.opencontainers.image.licenses="MIT"
RUN apk add --no-cache git ca-certificates postgresql17-client && adduser -D -u 10001 fireguild && mkdir -p /srv/data && chown -R fireguild /srv
COPY --from=build /out/fireguild /usr/local/bin/fireguild
USER fireguild
WORKDIR /srv
ENV FIREGUILD_CONFIG=/srv/fireguild.yaml
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=20s CMD wget -qO- http://127.0.0.1:8080/healthz >/dev/null || exit 1
ENTRYPOINT ["fireguild"]
CMD ["serve"]
