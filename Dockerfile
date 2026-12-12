# syntax=docker/dockerfile:1

# The pages: a static SvelteKit build in /src/web/build.
FROM node:26 AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN --mount=type=cache,target=/root/.npm npm ci
COPY web/ ./
RUN npm run build

# The server, with the pages embedded.
FROM golang:1 AS server
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
COPY --from=web /src/web/build ./web/build
ARG VERSION=dev
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 go build -trimpath \
    -ldflags "-s -w -X github.com/ReignBock/myfi/internal/version.Version=${VERSION}" \
    -o /out/myfi ./cmd/myfi

FROM gcr.io/distroless/static-debian13:nonroot
LABEL org.opencontainers.image.source="https://github.com/ReignBock/myfi" \
      org.opencontainers.image.licenses="MIT"
COPY --from=server /out/myfi /myfi
USER nonroot
EXPOSE 8080
ENTRYPOINT ["/myfi"]
