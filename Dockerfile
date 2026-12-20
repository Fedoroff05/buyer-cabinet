FROM golang:1.26-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY *.go ./
COPY dist ./dist
RUN go test ./... && CGO_ENABLED=1 go build -trimpath -o /cabinet .

FROM debian:bookworm-slim
RUN mkdir /data && chown 10001:10001 /data
COPY --from=build /cabinet /usr/local/bin/cabinet
USER 10001:10001
ENV PORT=8080 DB_PATH=/data/cabinet.db
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/cabinet"]
