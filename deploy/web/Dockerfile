# Web console image: static files served by Nginx; /api/, /mcp and the
# OAuth addresses of MCP are forwarded to ENVARK_SERVER_URL. Build from the repository root:
#   docker build -f deploy/web/Dockerfile -t envark/web .
FROM node:24-alpine AS build
RUN corepack enable
WORKDIR /src
COPY api/openapi.json ./api/openapi.json
COPY web/package.json web/pnpm-lock.yaml web/.pnpmfile.cjs ./web/
WORKDIR /src/web
RUN pnpm install --frozen-lockfile
COPY web/ ./
ARG VERSION=dev
RUN ENVARK_VERSION=${VERSION} pnpm build && rm -f dist/mockServiceWorker.js

FROM nginxinc/nginx-unprivileged:1.29-alpine
COPY deploy/web/default.conf.template /etc/nginx/templates/default.conf.template
COPY deploy/web/security-headers.conf /etc/nginx/snippets/security-headers.conf
COPY --from=build /src/web/dist /usr/share/nginx/html
ENV ENVARK_SERVER_URL=http://server:8080
# Substitute only our variables; nginx variables such as $host stay as they are.
ENV NGINX_ENVSUBST_FILTER=^ENVARK_
EXPOSE 8080
