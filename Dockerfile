FROM golang:1.27.3-alpine3.24 AS build
WORKDIR /src
ENV GOTOOLCHAIN=local
COPY go.mod go.sum ./
RUN go mod download
COPY api/gen ./api/gen
COPY internal ./internal
COPY migrations ./migrations
COPY services ./services

ARG SERVICE
ARG PACKAGE
RUN CGO_ENABLED=0 go build -trimpath -o /out/service "${PACKAGE:-./services/${SERVICE}/cmd}"

FROM alpine:3.24.4
COPY --from=build /out/service /usr/local/bin/service
USER 65532:65532
ENTRYPOINT ["/usr/local/bin/service"]
