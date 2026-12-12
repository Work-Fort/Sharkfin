# SPDX-License-Identifier: Apache-2.0

FROM --platform=$BUILDPLATFORM node:22-alpine AS web-build
RUN npm install -g pnpm@9.15.9
WORKDIR /src
COPY pnpm-lock.yaml pnpm-workspace.yaml ./
COPY client/ts/package.json client/ts/package.json
COPY web/package.json web/package.json
RUN pnpm install --frozen-lockfile
COPY client/ts/ client/ts/
COPY web/ web/
RUN pnpm --filter @workfort/sharkfin-client build \
    && pnpm --filter @workfort/sharkfin-ui build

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
COPY --from=web-build /src/web/dist /src/web/dist
ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev
RUN eval "$(mise activate bash)" && CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} VERSION=${VERSION} TAGS=ui mise run build:release

FROM --platform=$BUILDPLATFORM alpine:3.21 AS tts-models
RUN apk add --no-cache curl ca-certificates
ARG KOKORO_REV=1939ad2a8e416c0acfeecc08a694d14ef25f2231
ARG MISAKI_REV=fba1236595f2d2bf21d414ba6e57d25256afada3
RUN mkdir -p /tts-models \
    && curl -fsSL "https://huggingface.co/onnx-community/Kokoro-82M-v1.0-ONNX/resolve/${KOKORO_REV}/onnx/model_quantized.onnx" -o /tts-models/model_quantized.onnx \
    && curl -fsSL "https://huggingface.co/onnx-community/Kokoro-82M-v1.0-ONNX/resolve/${KOKORO_REV}/voices/af_heart.bin" -o /tts-models/af_heart.bin \
    && curl -fsSL "https://huggingface.co/onnx-community/Kokoro-82M-v1.0-ONNX/resolve/${KOKORO_REV}/tokenizer.json" -o /tts-models/tokenizer.json \
    && curl -fsSL "https://raw.githubusercontent.com/hexgrad/misaki/${MISAKI_REV}/misaki/data/us_gold.json" -o /tts-models/us_gold.json \
    && printf '%s\n' \
       'fbae9257e1e05ffc727e951ef9b9c98418e6d79f1c9b6b13bd59f5c9028a1478  /tts-models/model_quantized.onnx' \
       'd583ccff3cdca2f7fae535cb998ac07e9fcb90f09737b9a41fa2734ec44a8f0b  /tts-models/af_heart.bin' \
       '77a02c8e164413299b4b4c403b14f8e0e1c1b727db4d46a09d6327b861060a34  /tts-models/tokenizer.json' \
       'dc414872a49a28ae6c141463d502fd945f3b2fde040484fdc47d00cc4612686f  /tts-models/us_gold.json' \
       | sha256sum -c -

FROM alpine:3.21
RUN apk add --no-cache ca-certificates
COPY --from=build /src/build/sharkfin /usr/local/bin/sharkfin
COPY --from=tts-models /tts-models /opt/sharkfin/tts-models
COPY --from=web-build /src/web/node_modules/onnxruntime-web/dist/ort-wasm-simd-threaded.wasm /opt/sharkfin/tts-models/ort-wasm-simd-threaded.wasm
COPY --from=web-build /src/web/node_modules/onnxruntime-web/dist/ort-wasm-simd-threaded.mjs /opt/sharkfin/tts-models/ort-wasm-simd-threaded.mjs
ENTRYPOINT ["sharkfin"]
CMD ["daemon"]
