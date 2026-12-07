# syntax=docker/dockerfile:1
FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X github.com/phmotad/fireguild/internal/server.Version=${VERSION}" -o /out/fireguild ./cmd/fireguild

FROM alpine:3.22
RUN apk add --no-cache git ca-certificates postgresql17-client && adduser -D -u 10001 fireguild && mkdir -p /srv/data && chown -R fireguild /srv
COPY --from=build /out/fireguild /usr/local/bin/fireguild
USER fireguild
WORKDIR /srv
ENV FIREGUILD_CONFIG=/srv/fireguild.yaml
EXPOSE 8080
ENTRYPOINT ["fireguild"]
CMD ["serve"]
