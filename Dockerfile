FROM oven/bun:1.4.4@sha256:1d22548f177f4ff38e0c15baa3c2c46c6c2060ba2d1bc573bb4720b407548f1d AS builder

WORKDIR /build/web
COPY web/package.json web/bun.lock ./
RUN bun install --frozen-lockfile
COPY ./web ./
COPY ./VERSION /build/VERSION
RUN DISABLE_ESLINT_PLUGIN='true' VITE_REACT_APP_VERSION=$(cat /build/VERSION) bun run build

FROM golang:1.26.10-alpine@sha256:9ce231b28998b32e116927c61aa5c406183061d4f3f2d61b292c88e7f6bdf7ca AS builder2
ENV GO111MODULE=on CGO_ENABLED=0 GOWORK=off

ARG TARGETOS
ARG TARGETARCH
ENV GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH:-amd64}
ENV GOEXPERIMENT=greenteagc

WORKDIR /build

ADD go.mod go.sum ./
# relaykit and tokenkit are local submodules referenced via replace; their
# go.mod files must be present for go mod download to resolve the main module graph.
ADD relaykit/go.mod ./relaykit/go.mod
ADD tokenkit/go.mod ./tokenkit/go.mod
RUN go mod download

COPY . .
COPY --from=builder /build/web/dist ./web/dist
RUN go build -pgo="$(go list -m -f '{{.Dir}}' github.com/MoeForge/moejs)/default.pgo" -ldflags "-s -w -X 'github.com/QuantumNous/new-api/common.Version=$(cat VERSION)'" -o new-api

# The worker and ONNX Runtime are native to TARGETARCH. Model weights,
# tokenizer and licenses are identical on amd64 and arm64.
FROM calciumion/astrlink:0.3.8@sha256:40e5a8bb3d6e1399c008893ff57d336429537aac9909e2f7887ab85a801bef52 AS guard-worker

FROM scratch AS guard-model
ARG MODEL_URL=https://huggingface.co/QuantumNous/astrlink-guard/resolve/7216b6a3b897ef903d4b1ba367ae6fb95b0fa5e4
ADD --chmod=0444 --checksum=sha256:fce00fb8de579f06fb31e86bd50ddc3ab1c9a9163b19d38ba6b09313964d2210 ${MODEL_URL}/int8/astrlink-model.json /int8/astrlink-model.json
ADD --chmod=0444 --checksum=sha256:2c20003590d642e273c03c4c7c82d9849fa75f64bf29a71ec0a0c9a20ba4a150 ${MODEL_URL}/int8/config.json /int8/config.json
ADD --chmod=0444 --checksum=sha256:0a070d3113615e33ba3b84d6bd486f663a377c04c4b056e7381732179f51832a ${MODEL_URL}/int8/model_int8.onnx /int8/model_int8.onnx
ADD --chmod=0444 --checksum=sha256:0ba34216ceead01e0ae2dfd8e46d52b67e7aee80b04f722d9b758613a91c0067 ${MODEL_URL}/int8/model_int8.onnx_data /int8/model_int8.onnx_data
ADD --chmod=0444 --checksum=sha256:0cf3b235ef125658015a6c8026a5fe6f28088bf825101a990ec18a10200feef4 ${MODEL_URL}/int8/tokenizer.json /int8/tokenizer.json
ADD --chmod=0444 --checksum=sha256:c71d239df91726fc519c6eb72d318ec65820627232b2f796219e87dcf35d0ab4 ${MODEL_URL}/LICENSE /LICENSE
ADD https://huggingface.co/QuantumNous/astrlink-guard.git#7216b6a3b897ef903d4b1ba367ae6fb95b0fa5e4:licenses /licenses/

FROM debian:bookworm-slim@sha256:f06537653ac770703bc45b4b113475bd402f451e85223f0f2837acbf89ab020a AS runtime

RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates tzdata libasan8 wget \
    && rm -rf /var/lib/apt/lists/* \
    && update-ca-certificates

COPY --from=guard-worker /opt/astrlink/astrlink-privacy-worker /opt/astrlink/libonnxruntime.so.1.23.2 /opt/astrlink-guard/
COPY --from=guard-worker /usr/share/doc/astrlink/licenses/LICENSE /usr/share/doc/astrlink/licenses/LICENSING.md /licenses/astrlink-worker/
COPY --from=guard-worker /usr/share/doc/astrlink/notices/onnxruntime-1.23.2/ /licenses/onnxruntime/
COPY --from=guard-model /int8/ /opt/astrlink-guard/int8/
COPY --from=guard-model /LICENSE /licenses/astrlink-guard/LICENSE
COPY --from=guard-model /licenses/ /licenses/astrlink-guard/notices/

FROM runtime
COPY --from=builder2 /build/new-api /
COPY LICENSE NOTICE THIRD-PARTY-LICENSES.md /licenses/
EXPOSE 3000
WORKDIR /data
ENTRYPOINT ["/new-api"]
