# One image with the three Go binaries; the chart and compose pick the command.
FROM golang:1.26 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ENV CGO_ENABLED=0
RUN go build -trimpath -ldflags="-s -w" -o /out/orchestrator ./cmd/orchestrator \
 && go build -trimpath -ldflags="-s -w" -o /out/fleetsim ./cmd/fleetsim \
 && go build -trimpath -ldflags="-s -w" -o /out/pki ./cmd/pki

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/ /
USER 65532:65532
ENTRYPOINT ["/orchestrator"]
