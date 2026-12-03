FROM golang:1.26-alpine AS build
RUN apk add build-base git nodejs npm
WORKDIR /src
COPY . .
RUN --mount=type=cache,target=/root/.npm \
    npm ci
RUN --mount=type=cache,target=/root/.cache/go-build \
    --mount=type=cache,target=/root/go/pkg \
  make host

FROM alpine:latest
RUN apk add --no-cache ca-certificates && update-ca-certificates
COPY --from=build /src/out/yarr /usr/local/bin/yarr
ENV YARR_ADDR=0.0.0.0:7070 YARR_DB=/data/yarr.db
EXPOSE 7070
ENTRYPOINT ["/usr/local/bin/yarr"]
