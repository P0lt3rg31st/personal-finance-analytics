FROM golang:1.27.3-alpine3.24 AS build
WORKDIR /src
ENV GOTOOLCHAIN=local
COPY go.mod ./
COPY internal ./internal
COPY services ./services

ARG SERVICE
RUN CGO_ENABLED=0 go build -trimpath -o /out/service "./services/${SERVICE}/cmd"

FROM alpine:3.24.4
COPY --from=build /out/service /usr/local/bin/service
USER 65532:65532
ENTRYPOINT ["/usr/local/bin/service"]
