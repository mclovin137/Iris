FROM golang:1.26-bookworm AS construir
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /iris ./cmd/iris

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=construir /iris /iris
COPY config/iris.yaml config/precos.yaml /config/
ENV IRIS_ENDERECO=0.0.0.0:8088 IRIS_CONFIG=/config/iris.yaml IRIS_PRECOS=/config/precos.yaml
EXPOSE 8088
HEALTHCHECK --interval=15s --timeout=4s --retries=3 CMD ["/iris", "sonda"]
ENTRYPOINT ["/iris"]
CMD ["servir"]
