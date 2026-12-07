# A local MCP server that runs with Node (npx), served to the hub by
# fireguild bridge. Build it with the compose profile "bridge"; change the
# base image for servers in other languages (python:3.13-slim for uvx).
ARG FIREGUILD_VERSION=latest
FROM ghcr.io/phmotad/fireguild:${FIREGUILD_VERSION} AS fireguild

FROM node:22-alpine
COPY --from=fireguild /usr/local/bin/fireguild /usr/local/bin/fireguild
USER node
WORKDIR /home/node
EXPOSE 8790
HEALTHCHECK --interval=30s --timeout=5s --start-period=60s CMD wget -qO- http://127.0.0.1:8790/healthz >/dev/null || exit 1
ENTRYPOINT ["fireguild", "bridge", "-listen", ":8790", "--"]
