# envark-server image. Build from the repository root:
#   docker build -f deploy/server/Dockerfile -t envark/server .
FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath \
      -ldflags "-s -w -X github.com/FooFishes/EnvArk/internal/server.Version=${VERSION}" \
      -o /out/envark-server ./cmd/envark-server

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/envark-server /usr/local/bin/envark-server
EXPOSE 8080
USER nonroot:nonroot
ENTRYPOINT ["/usr/local/bin/envark-server"]
CMD ["serve"]
