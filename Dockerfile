# Discovery module image. The binary is static: exhibit stamps and Bates numbers are
# drawn in pure Go (internal/pdfstamp, on pdfcpu), so the runtime image carries no C
# library and no outside program.
FROM golang:1.27 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -o /out/discovery ./cmd/discovery

FROM gcr.io/distroless/static-debian13:nonroot
COPY --from=build /out/discovery /discovery
EXPOSE 8080
ENTRYPOINT ["/discovery", "serve"]
