# SPDX-License-Identifier: Apache-2.0

FROM --platform=$BUILDPLATFORM alpine:3.21 AS build
RUN apk add --no-cache bash git \
    && apk add --no-cache --repository=https://dl-cdn.alpinelinux.org/alpine/edge/community mise
SHELL ["/bin/bash", "-c"]
WORKDIR /src
COPY mise.toml ./
COPY .mise/ .mise/
RUN mise trust && mise install
COPY go.mod go.sum ./
RUN eval "$(mise activate bash)" && go mod download
COPY . .
ARG TARGETOS=linux
ARG TARGETARCH=amd64
ARG VERSION=dev
RUN eval "$(mise activate bash)" && CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} VERSION=${VERSION} mise run build:release

FROM alpine:3.21
RUN apk add --no-cache ca-certificates
COPY --from=build /src/build/sharkfin /usr/local/bin/sharkfin
ENTRYPOINT ["sharkfin"]
CMD ["daemon"]
