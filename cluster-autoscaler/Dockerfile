#############      builder                                  #############
FROM golang:1.26 AS builder

WORKDIR /go/src/github.com/gardener/autoscaler
COPY . .

RUN .ci/build

#############      base                                     #############
FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5 AS base
WORKDIR /

#############      cluster-autoscaler               #############
FROM base AS cluster-autoscaler

COPY --from=builder /go/src/github.com/gardener/autoscaler/cluster-autoscaler/cluster-autoscaler /cluster-autoscaler

# Copy the VERSION file which helps in printing g/autoscaler version
COPY --from=builder /go/src/github.com/gardener/autoscaler/VERSION /VERSION

CMD ["/cluster-autoscaler"]
