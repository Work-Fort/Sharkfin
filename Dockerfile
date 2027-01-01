# SPDX-License-Identifier: Apache-2.0

FROM --platform=$BUILDPLATFORM node:26-alpine AS web-build
RUN npm install -g pnpm@12.31.0
WORKDIR /src
COPY package.json pnpm-lock.yaml pnpm-workspace.yaml ./
COPY client/ts/package.json client/ts/package.json
COPY web/package.json web/package.json
RUN pnpm install --frozen-lockfile
COPY client/ts/ client/ts/
COPY web/ web/
RUN pnpm --filter @workfort/sharkfin-client build \
    && pnpm --filter @workfort/sharkfin-ui build

FROM --platform=$BUILDPLATFORM alpine:3.25 AS build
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
COPY --from=web-build /src/web/dist /src/web/dist
ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev
RUN eval "$(mise activate bash)" && CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} VERSION=${VERSION} TAGS=ui mise run build:release

FROM alpine:3.25
RUN apk add --no-cache ca-certificates tzdata
COPY --from=build /src/build/sharkfin /usr/local/bin/sharkfin
ENTRYPOINT ["sharkfin"]
CMD ["daemon"]
