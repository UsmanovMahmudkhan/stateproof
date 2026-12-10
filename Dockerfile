FROM golang:1.26.12-bookworm@sha256:3b99e9aac875be108f84977411858dff8155b1ee26f154a4c025139f7b3353ff AS source
WORKDIR /src
COPY go.mod compose.go docker-compose.yml ./
COPY cmd/ cmd/
COPY internal/ internal/

FROM source AS checks
RUN test -z "$(gofmt -l compose.go cmd internal)" && go vet ./... && go test -race ./...
RUN go test ./internal/diff -run '^$' -fuzz '^FuzzRowOrder$' -fuzztime 5s -parallel 2

FROM source AS build
RUN CGO_ENABLED=0 go build -trimpath -buildvcs=false -o /stateproof ./cmd/stateproof

FROM scratch AS cli-artifact
COPY --chmod=0555 --from=build /stateproof /stateproof

FROM scratch AS runner
COPY --chmod=0555 --from=build /stateproof /stateproof
USER 65532:65532
ENTRYPOINT ["/stateproof", "_runner"]

FROM scratch AS runner-native
COPY --chmod=0555 bin/stateproof /stateproof
USER 65532:65532
ENTRYPOINT ["/stateproof", "_runner"]
