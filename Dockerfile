# Runs the MCP server (`clio mcp`, stdio). Directories such as Glama build this
# image to list the server's tools; for everyday use install the binary instead.
FROM golang:1.26 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath \
    -ldflags "-s -w -X github.com/linhn0617/clio/internal/cli.version=${VERSION}" \
    -o /out/clio ./cmd/clio

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/clio /usr/local/bin/clio
ENTRYPOINT ["clio", "mcp"]
