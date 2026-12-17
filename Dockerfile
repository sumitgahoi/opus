FROM golang:1.27.3-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/opus ./cmd/server && \
    CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/opus-bind-oidc ./cmd/bind-oidc

RUN mkdir -p /out/artwork && chown 65532:65532 /out/artwork

FROM scratch
COPY --from=build --chown=65532:65532 /out/artwork /var/lib/opus/artwork
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /out/opus /out/opus-bind-oidc /app/
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/app/opus"]
CMD ["-addr", "0.0.0.0:8080"]
