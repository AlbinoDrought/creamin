FROM golang:1.25-alpine AS build

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY main.go ./
COPY internal ./internal
RUN go vet ./... \
  && go test ./... \
  && CGO_ENABLED=0 go build -o /creamin .

FROM alpine:3
RUN apk add --no-cache ca-certificates
COPY --from=build /creamin /creamin
ENTRYPOINT ["/creamin"]
